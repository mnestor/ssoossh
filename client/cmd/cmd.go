// Package cmd wires up the ssoossh client's cobra command tree using
// bep/simplecobra, mirroring the structure Hugo uses for its own CLI: a
// single flat package, a root Commander holding shared state (config, API
// client, SSH agent), and leaf/group commands reaching that state at
// runtime via cd.Root.Command.(*RootCommand) rather than an import-time
// dependency back to this package.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/bep/simplecobra"
	"github.com/italypaleale/go-kit/signals"
	"github.com/spf13/cobra"

	"github.com/mnestor/ssoossh/client/config"
	"github.com/mnestor/ssoossh/internal/api"
	"github.com/mnestor/ssoossh/internal/crypto/ssh/agent"
	"github.com/mnestor/ssoossh/internal/tracelog"
)

var _ simplecobra.Commander = (*RootCommand)(nil)

// RootCommand is the root `ssoossh` command. Config, the API client, and the
// SSH agent are held here; PreRun populates them once per process (a CLI
// process calls Execute exactly once, so unlike the earlier sync.Once-based
// version, no extra guard is needed), and other commands reach them via
// cd.Root.Command.(*RootCommand).
type RootCommand struct {
	cfg     *config.Config
	api     api.Client
	ssh     agent.Agent
	initErr error

	// agentFallback is why the ssh-agent could not be used when key files
	// were used instead, nil otherwise. ssh inspect reports it.
	agentFallback error

	// newConfig, newAPIClient, newSSHAgent, newFileAgent and caCachePath are
	// overridable seams for PreRun, so tests can inject fakes instead of
	// hitting a real server/ssh-agent/config file on disk.
	newConfig    func(cmd *cobra.Command) (*config.Config, error)
	newAPIClient func(cfg *config.Config) (api.Client, error)
	newSSHAgent  func() (agent.Agent, error)
	newFileAgent func(path string) (agent.Agent, error)
	// caCachePath returns where the CA key cache lives. A seam of its own
	// because it is the one path here that resolves against $HOME without
	// the config file having named it, and a test that wrote there would be
	// writing to the developer's own cache. Returning "" disables the cache
	// entirely, which is what an unset HOME does in production too.
	caCachePath func() string

	// cobraRoot is the assembled *cobra.Command, captured by Init. It is the
	// only way out of simplecobra to the tree itself: simplecobra.Exec keeps
	// its root Commandeer unexported and exposes it only as Execute's return
	// value, but Init is handed the Commandeer directly, and by the time
	// simplecobra.New returns, every subcommand has been added beneath this
	// pointer. That is what lets CobraCommandForManpage generate from the
	// real tree without executing anything.
	cobraRoot *cobra.Command

	commands []simplecobra.Commander
}

// Name implements simplecobra.Commander.
func (r *RootCommand) Name() string { return "ssoossh" }

// Commands implements simplecobra.Commander.
func (r *RootCommand) Commands() []simplecobra.Commander { return r.commands }

// Init implements simplecobra.Commander.
func (r *RootCommand) Init(cd *simplecobra.Commandeer) error {
	cmd := cd.CobraCommand
	r.cobraRoot = cmd
	// Runnable like every group, so unknown subcommands reach
	// rejectUnknownSubcommand; usageTemplate keeps the usage to one line.
	// Children inherit the template.
	cmd.Use = r.Name() + " [command]"
	cmd.Args = rejectUnknownSubcommand
	cmd.SetUsageTemplate(usageTemplate)
	cmd.SetHelpCommand(newHelpCommand())
	cmd.SetFlagErrorFunc(describeFlagError)

	// --version, the flag nearly every CLI answers to, printing what
	// `ssoossh version` prints. Declared here rather than left to cobra so
	// it cannot claim -v, which is verbosity. Cobra answers it before
	// PreRun, so it loads nothing.
	cmd.Version = versionLine()
	cmd.SetVersionTemplate("{{.Version}}\n")
	cmd.Flags().Bool("version", false, "print the version and exit (the same as `ssoossh version`)")
	cmd.Short = "The ssoossh client: turns a browser sign-in into a short-lived SSH certificate, from your ssh_config."
	cmd.Long = "The ssoossh client turns a browser sign-in into a short-lived SSH certificate. " +
		"ssh runs it for you, from ssh_config: it generates a fresh keypair, sends the public " +
		"key to the ssoossh server, opens your browser so you can sign in and approve, and " +
		"loads the signed certificate into your ssh-agent, or writes key files when there is " +
		"no agent. Private keys never leave this machine, and a valid certificate is reused " +
		"until it expires. It also answers sshd's AuthorizedPrincipalsCommand on hosts " +
		"(`host`) and gets certificates for unattended jobs (`service`).\n\n" +
		"Start with `ssoossh ssh config`, which prints the ssh_config lines to add.\n\n" +
		"Configuration is read from /etc/ssoossh/ssoossh.yaml, then ~/.config/ssoossh.yaml, " +
		"then the file named by --config (on Windows, %ProgramData%\\ssoossh\\ssoossh.yaml " +
		"and %AppData%\\ssoossh\\ssoossh.yaml). Flags override the files, except for settings " +
		"an administrator has locked. -v traces what a command does; --debug prints the " +
		"resolved settings and where each one came from.\n\n" +
		"Documentation: https://mnestor.github.io/ssoossh/"

	cmd.PersistentFlags().StringP("config", "c", "", "path to an extra config file, merged after the standard locations")
	cmd.PersistentFlags().String("server", "", "server address, e.g. https://ssh.example.com; https is assumed when no scheme is given")

	// Hidden: a diagnostic aid, not part of the command's advertised
	// surface. $SSOOSSH_DEBUG does the same thing for invocations whose
	// command line is not yours to edit — see debugEnabled.
	cmd.PersistentFlags().Bool(debugFlagName, false,
		"print the resolved configuration, its sources, and key storage to stderr")
	if err := cmd.PersistentFlags().MarkHidden(debugFlagName); err != nil {
		return fmt.Errorf("hide --%s: %w", debugFlagName, err)
	}

	// Not hidden, unlike --debug: -v is what people already reach for, and
	// it is what a bug report should be asked to include. $SSOOSSH_VERBOSE
	// carries the same count where the command line is not yours to edit.
	cmd.PersistentFlags().CountP(verboseFlagName, "v",
		"trace what the command is doing, to stderr; repeat for more (-v steps, -vv requests and files, -vvv bodies)")

	return nil
}

// PreRun implements simplecobra.Commander. It loads config and constructs
// the API client and SSH agent. Failures are captured in initErr rather
// than returned, so cobra still prints the invoked subcommand's usage
// instead of the root's; leaf commands check InitErr() before doing
// anything that needs Config/API/Agent.
func (r *RootCommand) PreRun(this, runner *simplecobra.Commandeer) error {
	// A bare `ssoossh` only prints help. Loading config, fetching the CA
	// and resolving the agent for that put network traffic and agent
	// warnings in front of the help text.
	if runner.Command == simplecobra.Commander(r) {
		return nil
	}

	// runner, not this: PreRun is called once per ancestor while walking
	// root -> leaf (see bep/simplecobra's Commandeer.init), and `this` is
	// always root's own Commandeer here — it never carries a leaf's local
	// flags (e.g. ssh login's --key-type). `runner` is the actually-invoked
	// command, with every inherited persistent flag and its own local flags
	// already merged, so it's the one newConfig must read.

	// Tracing is installed before anything else, so config-loading warnings
	// and every trace
	// point below reach the handler this installs rather than the default
	// one. Cheap when no verbosity was asked for: the level is Warn, which
	// is what the default handler already emitted.
	verbosity := verbosityFor(runner.CobraCommand)
	installTracing(os.Stderr, verbosity)
	slog.Log(context.Background(), tracelog.LevelFor(1), "starting",
		"command", runner.CobraCommand.CommandPath(), "verbosity", verbosity)

	// Deferred so every return path below reports, including the failing
	// ones — a startup that did not finish is when this is most useful, and
	// the alternative is a report at each of five early returns.
	if debugEnabled(runner.CobraCommand) {
		defer func() {
			writeDebugReport(os.Stderr, r.cfg, r.agentForDebug(), runner.CobraCommand.CommandPath(), r.initErr)
		}()
	}

	cfg, err := r.newConfig(runner.CobraCommand)
	if err != nil {
		r.initErr = fmt.Errorf("load config: %w", err)
		return nil
	}
	r.cfg = cfg
	slog.Info("configuration loaded", "server", cfg.Server, "sources", len(cfg.Sources))
	for _, src := range cfg.Sources {
		slog.Debug("config source", "source", src.String())
	}

	// An offline command stops here. Config is already loaded, since even a
	// command that never talks to the server has to know where its own
	// local files live, but everything below either reaches the network
	// (the CA fetch) or exists only to serve something that does. Skipping
	// it is the point rather than an optimization: `host principals` runs on
	// every sshd login attempt -- unprivileged, as whatever account
	// AuthorizedPrincipalsCommandUser names -- and must answer from local
	// state alone, and printing a version string is nobody's business but this
	// machine's. A serverOptional command stops here too, and asks the
	// server itself for the one thing it needs from it.
	if isOffline(runner.Command) || isServerOptional(runner.Command) {
		r.api = &offlineAPIClient{command: runner.CobraCommand.CommandPath()}
		return nil
	}

	apiClient, err := r.newAPIClient(cfg)
	if err != nil {
		r.initErr = describeAPIClientError(err)
		return nil
	}
	r.api = apiClient
	// Recorded before the lookup below overwrites it: afterwards a
	// configured key and a fetched one are indistinguishable, and only the
	// first is worth reporting as a trusted CA (see
	// config.Config.CAPubkeyPinned). A cached key is a fetched key, not a
	// pinned one -- reporting it would tell the server the fingerprint of a
	// key it handed us itself.
	cfg.CAPubkeyPinned = len(cfg.CAPubkey) > 0
	if !cfg.CAPubkeyPinned {
		cfg.CAPubkey, err = resolveCAKeys(runner.CobraCommand.Context(), apiClient, r.caCacheFile())
		if err != nil {
			r.initErr = fmt.Errorf("get CA public key: %w", err)
			return nil
		}
	}

	a, err := r.resolveAgent(cfg)
	if err != nil {
		r.initErr = err
		return nil
	}
	r.ssh = a
	slog.Info("key storage resolved", "type", a.Type(), "backend", a.Backend())
	r.initErr = r.ssh.SetCA(cfg.CAPubkey...)

	return nil
}

// describeAPIClientError says which setting to fix when the API client
// cannot be built. "build API client: server URL is required" named an
// internal step and no setting.
func describeAPIClientError(err error) error {
	if errors.Is(err, api.ErrNoServerURL) {
		return errors.New("no server configured; set server in your ssoossh.yaml or pass --server")
	}
	return fmt.Errorf("%w; set it with --server or the server setting", err)
}

// caCacheFile returns where the CA key cache lives, or "" when no seam is
// installed. A RootCommand built as a struct literal rather than by
// newExec — which is every test — gets a disabled cache that way, instead
// of a nil dereference or, worse, a write into the developer's own
// ~/.cache.
func (r *RootCommand) caCacheFile() string {
	if r.caCachePath == nil {
		return ""
	}
	return r.caCachePath()
}

// agentForDebug returns the resolved agent for the debug report, or nil
// when there is none. A plain `r.ssh` would hand the report a non-nil
// interface holding a nil pointer whenever agent resolution failed, and it
// would then call Type() on it.
func (r *RootCommand) agentForDebug() agentDescriber {
	if r.ssh == nil {
		return nil
	}
	return r.ssh
}

// resolveAgent decides where keys and certificates are kept, honoring the
// two settings that describe it:
//
//   - use_agent states the preference. Turning it off means "do not touch my
//     ssh-agent", so a running agent is not consulted at all — quietly using
//     one anyway would be exactly the thing the setting exists to prevent.
//   - fallback_file_agent decides what happens when an agent was wanted but
//     is unreachable: key files, or fail closed.
func (r *RootCommand) resolveAgent(cfg *config.Config) (agent.Agent, error) {
	if !cfg.UseAgent {
		a, err := r.newFileAgent(cfg.Filename)
		if err != nil {
			return nil, fmt.Errorf("open key file storage: %w", err)
		}
		return a, nil
	}

	a, err := r.newSSHAgent()
	if err == nil {
		return a, nil
	}
	if !cfg.FallbackFileAgent {
		return nil, fmt.Errorf("connect to ssh-agent: %w", err)
	}

	// Info, not Warn: with fallback_file_agent on, key files are the
	// configured answer to "no agent", and a warning on every invocation
	// of ca or service retrieve under cron is noise. ssh login says where
	// it stored the certificate, and ssh inspect says why it checked files.
	slog.Info("no ssh-agent reachable; using key files", "error", err)
	r.agentFallback = err
	a, err = r.newFileAgent(cfg.Filename)
	if err != nil {
		return nil, fmt.Errorf("no ssh-agent, and key file storage failed too: %w", err)
	}
	return a, nil
}

// Run implements simplecobra.Commander. The root command has no action of
// its own — invoked bare, it just prints help — only its subcommands do
// real work.
func (r *RootCommand) Run(ctx context.Context, cd *simplecobra.Commandeer, args []string) error {
	return cd.CobraCommand.Help()
}

// Config returns the loaded client configuration. Only valid once InitErr()
// is nil.
func (r *RootCommand) Config() *config.Config { return r.cfg }

// API returns the configured API client. Only valid once InitErr() is nil.
// For an offline command it is an offlineAPIClient, which refuses every
// call rather than reaching the server.
func (r *RootCommand) API() api.Client { return r.api }

// Agent returns the configured SSH agent (live agent or file-backed
// fallback). Only valid once InitErr() is nil, and nil for an offline
// command: those get no key storage at all, since deciding where keys live
// is only meaningful for a command that obtains one.
func (r *RootCommand) Agent() agent.Agent { return r.ssh }

// InitErr reports whether PreRun failed. Subcommand Run functions must
// check this before using Config/API/Agent.
func (r *RootCommand) InitErr() error { return r.initErr }

// newAPIClientFromConfig builds the default api.Client from the loaded client
// config, mapping config.Config's TLS options into api.Config (internal/
// can't import client/config back, see
// https://mnestor.github.io/ssoossh/internals/invariants/, so the mapping has
// to happen on this side).
func newAPIClientFromConfig(cfg *config.Config) (api.Client, error) {
	return api.NewClient(api.Config{
		ServerURL:      cfg.Server,
		SkipVerifySSL:  cfg.SkipVerifySSL,
		RequestTimeout: cfg.RequestTimeout,
		DialTimeout:    cfg.DialTimeout,
		// The client is a terminal program, so its tracing belongs on the
		// handler installed by installTracing. pam_ssoossh deliberately
		// passes no logger — see api.Config.Logger.
		Logger: slog.Default(),
	})
}

func newExec() (*simplecobra.Exec, error) {
	root := &RootCommand{
		newConfig:    config.NewConfig,
		newAPIClient: newAPIClientFromConfig,
		newSSHAgent:  agent.NewSSHAgent,
		newFileAgent: agent.NewFileAgent,
		caCachePath:  config.CACacheFile,
	}
	root.commands = []simplecobra.Commander{
		newCACommand(),
		newSSHCommand(),
		newHostCommand(),
		newServiceCommand(),
		newVersionCommand(),
	}
	return simplecobra.New(root)
}

// Execute runs the ssoossh client CLI.
func Execute() {
	ctx := signals.SignalContext(context.Background())

	x, err := newExec()
	if err != nil {
		slog.Error("failed to initialize command tree", "error", err)
		os.Exit(1)
	}

	if cd, err := x.Execute(ctx, os.Args[1:]); err != nil {
		os.Exit(reportError(os.Stderr, cd, err))
	}
}

// newManpageRoot assembles the real command tree for documentation, with
// every PreRun seam left nil.
//
// Nil is the point rather than an oversight. simplecobra.New compiles the
// whole tree — running each command's Init, registering every flag, and
// nesting every subcommand — without running PreRun, which only fires from
// cobra's PreRunE during an actual Execute. So a docs build needs no
// config file, no ssh-agent, and no reachable server, and leaving the
// seams nil is what proves it stays that way: reintroducing an Execute
// here would nil-panic instead of quietly reading the developer's own
// configuration and dialing out for the CA.
func newManpageRoot() (*RootCommand, error) {
	root := &RootCommand{
		commands: []simplecobra.Commander{
			newCACommand(),
			newSSHCommand(),
			newHostCommand(),
			newServiceCommand(),
			newVersionCommand(),
		},
	}

	if _, err := simplecobra.New(root); err != nil {
		return nil, fmt.Errorf("initialize command tree: %w", err)
	}
	if root.cobraRoot == nil {
		return nil, fmt.Errorf("command tree compiled without capturing the cobra root")
	}
	return root, nil
}

// CobraCommandForManpage returns the root cobra.Command tree for man page
// generation. It is the same tree Execute runs, so a flag or subcommand
// added anywhere below appears in the generated pages without anyone
// having to remember to mirror it — which is the whole reason this exists
// rather than gendocs hand-building a parallel tree.
func CobraCommandForManpage() (*cobra.Command, error) {
	root, err := newManpageRoot()
	if err != nil {
		return nil, err
	}
	return root.cobraRoot, nil
}
