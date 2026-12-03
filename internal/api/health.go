package api

import (
	"net/http"
	"time"
)

// HTTP/2 health checks on the ordinary-call transport. A connection that
// has read nothing for pingAfter is sent a PING, and is closed when no
// answer comes within pingTimeout. Added after a field failure: a stateful
// middlebox between a host and the server silently dropped one direction
// of a kept-alive connection, and the next lookup was written into it and
// waited out its whole timeout. The ping finds such a connection while it
// is idle, so the next call dials anew, and on a path that is only idle
// the pings themselves keep the middlebox's flow state alive.
//
// 15 s is well inside the idle timeouts of common firewalls and NATs, and
// a well-behaved peer answers a PING within one round trip, so 5 s only
// fails a path that is already unusable. Neither applies to HTTP/1.1,
// which has no PING: there the dialer's TCP keep-alive (30 s, on both
// dialers NewClient can install) and the caller's own retries are what
// recover.
const (
	pingAfter   = 15 * time.Second
	pingTimeout = 5 * time.Second
)

// healthChecks is the HTTP/2 configuration on every transport this
// package builds: ordinary calls, the CLI's included, and the events
// stream. Ordinary calls are short, so a ping only ever finds a dead
// connection sooner. The events stream is silent until a human decides,
// so there a ping is the only way to tell a dead server from a slow
// decision; readOutcome treats the connection it closes as a dropped
// stream and reconnects.
func healthChecks() *http.HTTP2Config {
	return &http.HTTP2Config{SendPingTimeout: pingAfter, PingTimeout: pingTimeout}
}

// IdleCloser is a client that pools connections. ssoossh-nss calls it
// after an attempt that got no answer, so the retry dials a fresh
// connection rather than reusing one that may be dead. HTTPClient
// implements it.
type IdleCloser interface {
	// CloseIdleConnections closes every pooled connection not carrying a
	// request.
	CloseIdleConnections()
}

var _ IdleCloser = (*HTTPClient)(nil)

// CloseIdleConnections implements IdleCloser.
func (c *HTTPClient) CloseIdleConnections() { c.http.CloseIdleConnections() }
