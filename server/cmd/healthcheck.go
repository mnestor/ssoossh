package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/health"
)

// healthcheckCommand is `ssoosshd healthcheck`: a probe of a running
// instance's health listener, for a Docker HEALTHCHECK or any supervisor
// with no curl to hand (the images are distroless).
type healthcheckCommand struct {
	live    bool
	address string
	timeout time.Duration
}

// newHealthcheckCommand builds `ssoosshd healthcheck`.
func newHealthcheckCommand() simplecobra.Commander { return &healthcheckCommand{} }

// Name implements simplecobra.Commander.
func (c *healthcheckCommand) Name() string { return "healthcheck" }

// Commands implements simplecobra.Commander.
func (c *healthcheckCommand) Commands() []simplecobra.Commander { return nil }

// Init implements simplecobra.Commander.
func (c *healthcheckCommand) Init(cd *simplecobra.Commandeer) error {
	cmd := cd.CobraCommand
	cmd.Short = "Probe a running ssoosshd's health listener."
	cmd.Long = "Asks the health listener of a running ssoosshd (health.listen in its " +
		"configuration) whether the instance is ready: its database answers, its NATS " +
		"connections are up and its CA key signs, as far as its run mode needs each. " +
		"Works for serve, serve api and sign, and needs neither TLS nor a PROXY protocol " +
		"header, so it suits a Docker HEALTHCHECK.\n\n" +
		"The address comes from the configuration file (the same -c or file search as " +
		"serve), or from --address, which skips reading the file. --live asks only whether " +
		"the process answers at all.\n\n" +
		"Exit status: 0 when the instance is ready (or, with --live, alive); 1 otherwise, " +
		"with each failing check and its error."
	cmd.Args = cobra.NoArgs
	cmd.Flags().BoolVar(&c.live, "live", false, "check liveness (/healthz) instead of readiness (/readyz)")
	cmd.Flags().StringVar(&c.address, "address", "", "health listener to probe, as health.listen takes it (host:port or unix:/path); skips the configuration file")
	cmd.Flags().DurationVar(&c.timeout, "timeout", 10*time.Second, "how long to wait for the answer")
	return nil
}

// PreRun implements simplecobra.Commander.
func (c *healthcheckCommand) PreRun(this, runner *simplecobra.Commandeer) error { return nil }

// Run implements simplecobra.Commander.
func (c *healthcheckCommand) Run(ctx context.Context, cd *simplecobra.Commandeer, args []string) error {
	network, address, err := c.target(cd.CobraCommand)
	if err != nil {
		return err
	}

	path := "/readyz"
	if c.live {
		path = "/healthz"
	}
	status, body, err := probe(ctx, network, address, path, c.timeout)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return notReadyError(status, body)
	}
	fmt.Fprintln(cd.CobraCommand.OutOrStdout(), strings.TrimPrefix(path, "/")+": ok")
	return nil
}

// target is where to probe: --address, or health.listen from the
// configuration. The file is only loaded, not validated: a probe that runs
// every few seconds must not repeat a start's warnings into the log each
// time.
func (c *healthcheckCommand) target(cmd *cobra.Command) (network, address string, err error) {
	if c.address != "" {
		return config.HealthConfig{Listen: c.address}.ProbeAddress()
	}
	cfg, err := config.Load(cmd)
	if err != nil {
		return "", "", err
	}
	return cfg.Health.ProbeAddress()
}

// maxProbeBody caps how much of the answer is read; a report is a few
// hundred bytes.
const maxProbeBody = 64 << 10

// probe sends GET path to the listener at network and address and returns
// the status and body.
func probe(ctx context.Context, network, address, path string, timeout time.Duration) (int, []byte, error) {
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, network, address)
			},
		},
	}
	// The host is a placeholder: the dialer above ignores it, and the
	// health listener checks no Host.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://ssoosshd-health"+path, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("build the probe request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("no answer from the health listener at %s %s: %w", network, address, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProbeBody))
	if err != nil {
		return 0, nil, fmt.Errorf("read the health listener's answer: %w", err)
	}
	return resp.StatusCode, body, nil
}

// notReadyError describes a non-200 answer: each failing check and its
// error when the body is a readiness report, otherwise the status.
func notReadyError(status int, body []byte) error {
	var report health.Report
	if err := json.Unmarshal(body, &report); err != nil || len(report.Checks) == 0 {
		return fmt.Errorf("not ready: the health listener answered HTTP %d", status)
	}
	var failing []string
	for name, result := range report.Checks {
		if result != "ok" {
			failing = append(failing, name+": "+result)
		}
	}
	if len(failing) == 0 {
		return fmt.Errorf("not ready: the health listener answered HTTP %d", status)
	}
	slices.Sort(failing)
	return errors.New("not ready: " + strings.Join(failing, "; "))
}
