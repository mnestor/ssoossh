package controller

import (
	"reflect"
	"testing"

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
				Pin:       service.SourceAddressAxisSettings{Mode: "optional", MaxExpansionIPv4: 24, MaxExpansionIPv6: 64, AllowedNetworks: []string{"10.0.0.0/8"}, MaxEntries: 8},
				Retrieval: service.SourceAddressAxisSettings{Mode: "disabled"},
			},
			want: &webtypes.SourceAddressPolicyResponse{
				Pin:       webtypes.SourceAddressAxisResponse{Mode: "optional", MaxExpansionIPv4: 24, MaxExpansionIPv6: 64, AllowedNetworks: []string{"10.0.0.0/8"}, MaxEntries: 8},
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
