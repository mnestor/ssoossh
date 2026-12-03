package controller

import (
	"reflect"
	"testing"

	"github.com/mnestor/ssoossh/server/model"
	"github.com/mnestor/ssoossh/server/service"
	"github.com/mnestor/ssoossh/server/webtypes"
)

// TestNewSourceAddressPolicyResponse pins the wire mapping of the service
// type's source-address settings.
func TestNewSourceAddressPolicyResponse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   *service.SourceAddressPolicy
		want *webtypes.SourceAddressPolicyResponse
	}{
		{name: "should map nothing for a type without the policy", in: nil, want: nil},
		{
			name: "should map both axes, with an empty list rather than null",
			in: &service.SourceAddressPolicy{
				Pin:       service.SourceAddressAxisSettings{Mode: "optional", MaxExpansionIPv4: 24, MaxExpansionIPv6: 64, DefaultPrefixIPv4: 32, DefaultPrefixIPv6: 128, AllowedNetworks: []string{"10.0.0.0/8"}, MaxEntries: 8},
				Retrieval: service.SourceAddressAxisSettings{Mode: "disabled"},
			},
			want: &webtypes.SourceAddressPolicyResponse{
				Pin:       webtypes.SourceAddressAxisResponse{Mode: "optional", MaxExpansionIPv4: 24, MaxExpansionIPv6: 64, DefaultPrefixIPv4: 32, DefaultPrefixIPv6: 128, AllowedNetworks: []string{"10.0.0.0/8"}, MaxEntries: 8},
				Retrieval: webtypes.SourceAddressAxisResponse{Mode: "disabled", AllowedNetworks: []string{}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := newSourceAddressPolicyResponse(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestNewEnrollmentRetrievalResponse pins how a retrieval row's outcome
// reaches the wire, including rows written before outcomes existed.
func TestNewEnrollmentRetrievalResponse(t *testing.T) {
	t.Parallel()

	refused := model.RetrievalOutcomeRefusedSource
	tests := []struct {
		name string
		in   model.EnrollmentRetrieval
		want model.RetrievalOutcome
	}{
		{name: "should carry a recorded outcome", in: model.EnrollmentRetrieval{SourceIP: "198.51.100.7", Outcome: &refused}, want: "refused_source"},
		{name: "should leave the outcome out for an older row", in: model.EnrollmentRetrieval{SourceIP: "198.51.100.7", Succeeded: true}, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := newEnrollmentRetrievalResponse(tt.in)
			if got.Outcome != tt.want || got.SourceIP != tt.in.SourceIP || got.Succeeded != tt.in.Succeeded {
				t.Errorf("got %+v, want outcome %q and the row's address and success", got, tt.want)
			}
		})
	}
}
