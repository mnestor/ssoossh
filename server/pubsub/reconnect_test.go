package pubsub

// Test methodology: the NATS connection behaviour lives in the options
// connectionOptions returns, so these apply them to a bare natsgo.Options
// and invoke the callbacks directly. No broker is needed for that; the
// broker-backed suite is nats_integration_test.go.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	natsgo "github.com/nats-io/nats.go"
)

// applyConnectionOptions applies connectionOptions to nats.go's defaults, the
// same starting point natsgo.Connect uses.
func applyConnectionOptions(t *testing.T, closed chan<- error, logger *slog.Logger) natsgo.Options {
	t.Helper()

	opts := natsgo.GetDefaultOptions()
	for _, opt := range connectionOptions(closed, logger) {
		if err := opt(&opts); err != nil {
			t.Fatalf("unexpected error applying a connection option: %v", err)
		}
	}
	return opts
}

func TestConnectionOptions_ShouldReconnectWithoutLimitWhenTheBrokerIsLost(t *testing.T) {
	t.Parallel()

	opts := applyConnectionOptions(t, make(chan error, 1), slog.Default())

	if opts.MaxReconnect != -1 {
		t.Errorf("got MaxReconnect %d, want -1 (no limit)", opts.MaxReconnect)
	}
}

func TestConnectionOptions_ShouldReportAnErrorWhenTheConnectionCloses(t *testing.T) {
	t.Parallel()

	closed := make(chan error, 1)
	opts := applyConnectionOptions(t, closed, slog.Default())

	opts.ClosedCB(&natsgo.Conn{})

	select {
	case err := <-closed:
		if err == nil {
			t.Error("got a nil error for a closed connection, want one describing the close")
		}
	default:
		t.Fatal("closing the connection reported nothing")
	}
}

func TestConnectionOptions_ShouldNotBlockWhenTheConnectionClosesTwice(t *testing.T) {
	t.Parallel()

	opts := applyConnectionOptions(t, make(chan error, 1), slog.Default())

	done := make(chan struct{})
	go func() {
		opts.ClosedCB(&natsgo.Conn{})
		opts.ClosedCB(&natsgo.Conn{})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a second close blocked on the report channel")
	}
}

func TestConnectionOptions_ShouldLogWhenTheConnectionDrops(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	opts := applyConnectionOptions(t, make(chan error, 1), logger)

	opts.DisconnectedErrCB(&natsgo.Conn{}, errors.New("broker went away"))

	if !strings.Contains(buf.String(), "broker went away") {
		t.Errorf("got log %q, want it to carry the disconnect error", buf.String())
	}
}

func TestConnectionOptions_ShouldLogWhenAReconnectAttemptFails(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	opts := applyConnectionOptions(t, make(chan error, 1), logger)

	opts.ReconnectErrCB(&natsgo.Conn{}, errors.New("tls: certificate expired"))

	if !strings.Contains(buf.String(), "tls: certificate expired") {
		t.Errorf("got log %q, want it to carry the failed attempt's error", buf.String())
	}
}

func TestConnectionOptions_ShouldLogWhenTheConnectionIsRestored(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	opts := applyConnectionOptions(t, make(chan error, 1), logger)

	opts.ReconnectedCB(&natsgo.Conn{})

	if !strings.Contains(buf.String(), "NATS connection restored") {
		t.Errorf("got log %q, want a restored line", buf.String())
	}
}

func TestPublishOptions_ShouldFailPublishesWhileReconnecting(t *testing.T) {
	t.Parallel()

	opts := natsgo.GetDefaultOptions()
	for _, opt := range publishOptions() {
		if err := opt(&opts); err != nil {
			t.Fatalf("unexpected error applying a publish option: %v", err)
		}
	}

	if opts.ReconnectBufSize != -1 {
		t.Errorf("got ReconnectBufSize %d, want -1 (no buffering while reconnecting)", opts.ReconnectBufSize)
	}
}

func TestCloseError(t *testing.T) {
	t.Parallel()

	cause := errors.New("authorization violation")

	tests := []struct {
		name  string
		cause error
		check func(t *testing.T, err error)
	}{
		{
			name:  "should wrap the recorded cause when nats.go has one",
			cause: cause,
			check: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, cause) {
					t.Errorf("got %v, want it to wrap %v", err, cause)
				}
			},
		},
		{
			name:  "should still return an error when no cause was recorded",
			cause: nil,
			check: func(t *testing.T, err error) {
				t.Helper()
				if err == nil {
					t.Error("got nil, want an error so Run still ends")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t, closeError(tt.cause))
		})
	}
}

func TestRun_ShouldReturnAnErrorWhenTheNATSConnectionCloses(t *testing.T) {
	t.Parallel()

	ps := newTestPubSub(t)
	ps.closed = make(chan error, 1)
	want := errors.New("connection closed for good")

	done := make(chan error, 1)
	go func() {
		done <- ps.Run(context.Background())
	}()
	ps.closed <- want

	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Errorf("got error %v, want %v", err, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run kept running after the NATS connection closed")
	}
}
