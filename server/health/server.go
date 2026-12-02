package health

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"time"
)

// Listen opens the health listener on network ("tcp" or "unix") and
// address. It is called during startup, not from Serve, so a port another
// instance already holds stops the process before it reports itself
// started.
//
// A socket left at a Unix socket path by an earlier process that did not
// shut down cleanly is removed first; it would otherwise fail every start
// after a crash. Anything else at that path is refused, never removed: a
// mistyped path must not delete a file.
func Listen(network, address string) (net.Listener, error) {
	if network == "unix" {
		if err := removeStaleSocket(address); err != nil {
			return nil, fmt.Errorf("health.listen: %w", err)
		}
	}
	ln, err := net.Listen(network, address)
	if err != nil {
		return nil, fmt.Errorf("health.listen: %w (set health.listen to a free address, or to \"\" to turn the health listener off)", err)
	}
	return ln, nil
}

// removeStaleSocket removes path if it is a socket and does nothing if it
// does not exist.
func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket", path)
	}
	return os.Remove(path)
}

// shutdownTimeout bounds how long Serve waits for in-flight probes once
// its context ends.
const shutdownTimeout = 5 * time.Second

// Serve answers h on ln until ctx ends, then shuts down. It returns nil
// after a shutdown and the listener's error if serving fails, so it can
// run as a servicerunner service.
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
	}

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	select {
	case err := <-served:
		return fmt.Errorf("health listener: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("health listener shutdown: %w", err)
		}
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("health listener: %w", err)
		}
		return nil
	}
}
