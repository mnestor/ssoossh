package pubsub

import (
	"context"
	"testing"

	natsgo "github.com/nats-io/nats.go"
)

// fixedStatus is a connection stuck in one state.
type fixedStatus natsgo.Status

func (s fixedStatus) Status() natsgo.Status { return natsgo.Status(s) }

func TestCheck_ShouldPassForTheInProcessBackend(t *testing.T) {
	t.Parallel()

	if err := newTestPubSub(t).Check(context.Background()); err != nil {
		t.Errorf("got %v, want nil: gochannel has no connection to lose", err)
	}
}

// A zero natsgo.Conn reports DISCONNECTED, the state a connection is in
// between losing the broker and reconnecting.
func TestCheck_ShouldFailWhenANATSConnectionIsDisconnected(t *testing.T) {
	t.Parallel()

	ps := &PubSub{pubConn: &natsgo.Conn{}, subConn: &natsgo.Conn{}}

	if err := ps.Check(context.Background()); err == nil {
		t.Error("got nil, want an error for a disconnected NATS connection")
	}
}

func TestCheckConnections(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		pub     natsgo.Status
		sub     natsgo.Status
		wantErr bool
	}{
		{name: "should pass when both connections are connected", pub: natsgo.CONNECTED, sub: natsgo.CONNECTED},
		{name: "should fail when the publisher is reconnecting", pub: natsgo.RECONNECTING, sub: natsgo.CONNECTED, wantErr: true},
		{name: "should fail when the subscriber is closed", pub: natsgo.CONNECTED, sub: natsgo.CLOSED, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := checkConnections(fixedStatus(tt.pub), fixedStatus(tt.sub))
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, want error: %v", err, tt.wantErr)
			}
		})
	}
}
