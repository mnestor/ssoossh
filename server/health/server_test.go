package health

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestListen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		network string
		address string
		wantErr bool
	}{
		{name: "should listen on a loopback TCP address", network: "tcp", address: "127.0.0.1:0"},
		{name: "should refuse an address with no port", network: "tcp", address: "127.0.0.1", wantErr: true},
		{name: "should refuse an unknown network", network: "udp", address: "127.0.0.1:0", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ln, err := Listen(tt.network, tt.address)
			if ln != nil {
				defer ln.Close()
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, want error: %v", err, tt.wantErr)
			}
		})
	}
}

func TestListen_ShouldNameTheSettingWhenTheAddressIsTaken(t *testing.T) {
	t.Parallel()

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	defer taken.Close()

	ln, err := Listen("tcp", taken.Addr().String())
	if ln != nil {
		ln.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "health.listen") {
		t.Errorf("got %v, want an error naming health.listen", err)
	}
}

// shortSocketDir returns a directory short enough for a Unix socket path;
// macOS refuses paths over 104 bytes, which t.TempDir often exceeds.
func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hc")
	if err != nil {
		t.Fatalf("make a socket directory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestListen_ShouldReplaceAStaleUnixSocket(t *testing.T) {
	t.Parallel()

	path := filepath.Join(shortSocketDir(t), "h.sock")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatalf("make a stale socket: %v", err)
	}
	// Leave the socket file behind, as a process that crashed would.
	stale.SetUnlinkOnClose(false)
	stale.Close()

	ln, err := Listen("unix", path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ln.Close()
}

func TestListen_ShouldRefuseToReplaceAFileThatIsNotASocket(t *testing.T) {
	t.Parallel()

	path := filepath.Join(shortSocketDir(t), "h.sock")
	if err := os.WriteFile(path, []byte("keep me"), 0o600); err != nil {
		t.Fatalf("write a file: %v", err)
	}

	ln, err := Listen("unix", path)
	if ln != nil {
		ln.Close()
	}
	if err == nil {
		t.Fatal("got nil, want an error for a path that is not a socket")
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Errorf("the file was removed: %v", statErr)
	}
}

func TestServe_ShouldAnswerUntilTheContextIsCanceled(t *testing.T) {
	t.Parallel()

	ln, err := Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, Handler(NewChecker(time.Second))) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatalf("get healthz: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("got status %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("got %v from Serve after cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running after its context was canceled")
	}
}

func TestServe_ShouldReturnAnErrorWhenTheListenerFails(t *testing.T) {
	t.Parallel()

	ln, err := Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ln.Close()

	err = Serve(context.Background(), ln, Handler(NewChecker(time.Second)))
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		t.Errorf("got %v, want the listener's error", err)
	}
}
