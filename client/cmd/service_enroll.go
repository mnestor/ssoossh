package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bep/simplecobra"
	"golang.org/x/crypto/ssh"

	"github.com/mnestor/ssoossh/client/config"
	"github.com/mnestor/ssoossh/internal/api"
	"github.com/mnestor/ssoossh/internal/crypto/ssh/keypair"
	"github.com/mnestor/ssoossh/internal/forcecommand"
	"github.com/mnestor/ssoossh/internal/version"
)

func newServiceEnrollCommand() simplecobra.Commander {
	var keyPath string
	var retrieve bool
	var extensions []string
	var forceCommand string

	cmd := &simpleCommand{
		name:          "enroll",
		requiredFlags: []string{"key"},
		short:         "Enroll a service keypair for unattended certificate issuance.",
		long: "Enrolls a keypair bound by the server to an enrollment code for later " +
			"certificate retrieval. The keypair is either generated here or already " +
			"present on disk.\n\n" +
			"The code is printed once and stored nowhere. Save it where the unattended " +
			"job that runs `service retrieve` can read it.\n\n" +
			"The approver picks which of their service accounts the enrollment is for, " +
			"in their browser. That account is named in this command's output along with " +
			"when the code stops being redeemable, since it is the sole principal of every " +
			"certificate the code produces.\n\n" +
			"The key files follow OpenSSH naming: the private key is <name>, the public " +
			"key is <name>.pub, and the certificate (once retrieved) is <name>-cert.pub. " +
			"The three files must be in the same directory for ssh to find them.\n\n" +
			"With --retrieve, the command immediately redeems the code once, writing the " +
			"certificate to <name>-cert.pub and reporting its details. If retrieval fails " +
			"after the code is printed, an error is returned but the code is not lost.\n\n" +
			"--extensions asks for certificate extensions. Nothing is requested by default, " +
			"which is the right posture for an unattended account: a service certificate that " +
			"needs no agent forwarding should not carry the permission to do it. What is asked " +
			"for is a request, not a grant — the approver sees it, can change it, and the " +
			"server bounds the result by cert_options.service.extensions either way, so this " +
			"flag cannot obtain anything the deployment has not permitted.\n\n" +
			"--force-command names the only command the certificates will run: sshd runs it " +
			"through the account's shell in place of whatever the connecting client asks for, " +
			"and passes the client's own command as $SSH_ORIGINAL_COMMAND. The approver sees it " +
			"exactly as given and approves it or denies the request; it cannot be changed after " +
			"approval. A ForceCommand in the target host's sshd_config takes precedence over it, " +
			"and it does not restrict port forwarding, which the extensions control.",
		example: "  # Generate a keypair and enroll it; prints the enrollment code once\n" +
			"  ssoossh service enroll --key /var/lib/deploy/.ssh/id_deploy\n\n" +
			"  # Enroll and fetch the first certificate straight away\n" +
			"  ssoossh service enroll --key ~/.ssh/id_deploy --retrieve\n\n" +
			"  # Certificates that can only run the backup job\n" +
			"  ssoossh service enroll --key ~/.ssh/id_backup --force-command '/usr/local/bin/backup --nightly'",
		init: func(cd *simplecobra.Commandeer) error {
			cd.CobraCommand.Flags().StringVar(&keyPath, "key", "",
				"keypair path (relative or absolute; required); generates both if neither <name> nor <name>.pub "+
					"exist, enrolls the existing <name>.pub otherwise")
			cd.CobraCommand.Flags().BoolVar(&retrieve, "retrieve", false,
				"immediately redeem the code and write the certificate to <name>-cert.pub")
			cd.CobraCommand.Flags().StringSliceVar(&extensions, "extensions", nil,
				"certificate extensions to request, comma-separated (e.g. permit-pty); "+
					"none by default, and the approver may change the set")
			cd.CobraCommand.Flags().StringVar(&forceCommand, "force-command", "",
				"the only command the certificates will run; the approver approves it as given or denies")
			return nil
		},
		run: func(ctx context.Context, cd *simplecobra.Commandeer, root *RootCommand, args []string) error {
			return runServiceEnroll(ctx, root, cd.CobraCommand.OutOrStdout(), cd.CobraCommand.ErrOrStderr(), keyPath, retrieve, extensions, forceCommand)
		},
	}
	return cmd
}

// runServiceEnroll enrolls a public key and prints the resulting enrollment
// code. See resolveServiceKey for how keyPath decides between generating a
// keypair and enrolling one that is already there.
//
// The approval prompt goes to errOut and the result (the code and the
// recipe) to out, so `service enroll ... > enrollment.txt` keeps the code
// while the person still sees what to approve.
func runServiceEnroll(ctx context.Context, root *RootCommand, out, errOut io.Writer, keyPath string, retrieve bool, extensions []string, forceCommand string) error {
	// checkArity has seen --key given; this catches it given empty.
	if keyPath == "" {
		return &usageError{msg: "--key must not be empty"}
	}
	// Checked before a key is generated or anything is sent: the server
	// refuses the same command, and by then a keypair would be on disk for
	// an enrollment that never existed.
	if forceCommand != "" {
		if err := forcecommand.Validate(forceCommand); err != nil {
			return &usageError{msg: "--" + err.Error()}
		}
	}

	cfg := root.Config()

	publicKey, err := resolveServiceKey(cfg, keyPath)
	if err != nil {
		return err
	}

	// Sent as asked, with no client-side defaulting: an empty set is the
	// default posture for a service certificate, and inventing a request
	// here would silently change what every existing enrollment gets. The
	// server applies the type ceiling and the grant axis regardless, so
	// this is a request rather than a claim.
	//
	// The host's own interface addresses go with it, each with its prefix
	// length, as the candidates the approver picks a source-address pin
	// from. Under NAT they are the addresses target hosts will see, which
	// the address ssoosshd observes is not. They restrict nothing on their
	// own: only the approver's selection does. Temporary IPv6 addresses go
	// apart, so the page can show them as rotating.
	local := api.LocalInterfaceAddresses()
	pending, err := root.API().CreateServiceEnrollment(ctx, publicKey, api.RequestedOptions{
		Extensions:               extensions,
		ForceCommand:             forceCommand,
		SourceAddresses:          local.Stable,
		TemporarySourceAddresses: local.Temporary,
	})
	if err != nil {
		return fmt.Errorf("request enrollment: %w", err)
	}

	fmt.Fprintf(errOut, "This is for obtaining a code for automatic certificate issuance for a single account:\n\n")
	if forceCommand != "" {
		fmt.Fprintf(errOut, "Its certificates will run only this command; check the approval page shows the same:\n\n    force-command: %s\n\n", forceCommand)
	}
	fmt.Fprintf(errOut, "Approve this request in your browser:\n\n    %s\n\n", pending.ApprovalURL)
	if cfg.TryOpenBrowser {
		openBrowser(ctx, errOut, pending.ApprovalURL)
	}
	fmt.Fprintln(errOut, "Waiting…")

	result, err := root.API().AwaitCertificate(ctx, pending)
	if err != nil {
		return describeWaitError(err, version.Name+" service enroll")
	}

	enrolled, err := enrollmentOutcome(result)
	if err != nil {
		return err
	}

	// Print the code and instructions.
	fmt.Fprintf(out, "\nYour enrollment code is: %s\n", enrolled.code)
	printEnrollmentIdentity(out, enrolled)
	printEnrollmentCodeAndPaths(out, keyPath)

	if retrieve {
		if err := retrieveRightAway(ctx, root, out, enrolled.code, keyPath); err != nil {
			return err
		}
	}

	printEnrollmentGuidance(out, enrolled, keyPath)
	return nil
}

// printEnrollmentIdentity names what the approver actually chose. The
// approval happens in a browser this operator is not looking at, so without
// this the only way to learn whose identity the certificates carry is to
// retrieve one and inspect it.
//
// Both lines are conditional: an older server sends neither field, and
// inventing a placeholder would be worse than saying nothing.
func printEnrollmentIdentity(out io.Writer, enrolled enrolledCode) {
	if enrolled.serviceAccount != "" {
		fmt.Fprintf(out, "It was approved for service account: %s\n", enrolled.serviceAccount)
		fmt.Fprintf(out, "Every certificate it retrieves carries that as its only principal.\n")
	}
	if !enrolled.expiresAt.IsZero() {
		fmt.Fprintf(out, "The code stops working on %s (in %s).\n",
			enrolled.expiresAt.Local().Format("2006-01-02 15:04:05 MST"),
			approximateDuration(time.Until(enrolled.expiresAt)))
	}
}

// approximateDuration renders how long is left in the largest unit that
// still says something useful. time.Duration's own String would print
// "719h58m12.4s" for a month, which answers the question in a form nobody
// reads at a glance.
//
// Truncated rather than rounded, so a freshly minted 90 day code reads as
// "89 days": for a credential's remaining life, understating is the safe
// direction, and the exact timestamp sits on the same line for anyone who
// needs the real answer.
func approximateDuration(d time.Duration) string {
	if d <= 0 {
		return "already expired"
	}
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	case d >= 2*time.Minute:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
}

// resolveServiceKey decides what to enroll for keyPath and returns the
// public key in authorized_keys form. What exists on disk decides:
//
//   - neither <keyPath> nor <keyPath>.pub: generate both
//   - both: enroll the existing <keyPath>.pub, leaving the private half alone
//   - only one of the two: an error naming the missing file
//
// The half-present cases are errors rather than something to work around
// because ssh will not use a certificate without the private key sitting
// beside it, so an enrollment built from a lone public key produces
// certificates nothing on this host can present.
func resolveServiceKey(cfg *config.Config, keyPath string) (string, error) {
	pubKeyPath := publicKeyPathFor(keyPath)

	privateExists, err := fileExists(keyPath)
	if err != nil {
		return "", err
	}
	publicExists, err := fileExists(pubKeyPath)
	if err != nil {
		return "", err
	}

	switch {
	case !privateExists && !publicExists:
		return generateServiceKeypair(cfg, keyPath)
	case privateExists && publicExists:
		pubData, err := os.ReadFile(pubKeyPath)
		if err != nil {
			return "", fmt.Errorf("read public key: %w", err)
		}
		return string(pubData), nil
	case publicExists:
		return "", fmt.Errorf("missing %s (ssh needs the private key beside the public one)", keyPath)
	default:
		return "", fmt.Errorf("missing %s (the public key must sit beside the private key)", pubKeyPath)
	}
}

// retrieveRightAway redeems code once and writes the certificate, so
// `--retrieve` proves the enrollment works rather than leaving the operator
// to find out when cron first runs. The code has already been printed by
// the time this is called: a failure here must not cost the operator the
// one copy of it they will ever see.
func retrieveRightAway(ctx context.Context, root *RootCommand, out io.Writer, code, keyPath string) error {
	certText, err := root.API().RetrieveServiceCertificate(ctx, code)
	if err != nil {
		return fmt.Errorf("retrieve certificate: %w", err)
	}

	if err := writeFileAtomic(certificatePathFor(keyPath), []byte(certText), 0644); err != nil {
		return err
	}

	fmt.Fprintf(out, "\nYour certificate has been retrieved right away:\n")

	// ParseAuthorizedKey, not ParsePublicKey: the server returns the
	// certificate in authorized_keys text form, and ParsePublicKey wants
	// wire-format bytes, so it fails on every certificate it is handed.
	cert, _, _, _, err := ssh.ParseAuthorizedKey([]byte(certText)) //nolint:dogsled // the comment/options/rest returns say nothing about a certificate.
	if err != nil {
		return fmt.Errorf("parse the retrieved certificate: %w", err)
	}
	sshCert, ok := cert.(*ssh.Certificate)
	if !ok {
		return fmt.Errorf("the server returned a public key, not a certificate")
	}
	writeCertificate(out, sshCert)
	return nil
}

// printEnrollmentGuidance prints the ssh_config recipe and the rules that
// make it work. Paths are absolute so a relative --key is unambiguous about
// where its files actually landed.
func printEnrollmentGuidance(out io.Writer, enrolled enrolledCode, keyPath string) {
	code := enrolled.code
	keyAbs := absOrAsGiven(keyPath)
	certAbs := absOrAsGiven(certificatePathFor(keyPath))
	pubAbs := absOrAsGiven(publicKeyPathFor(keyPath))

	// `Match user` names the account being connected to on the far side,
	// and for these certificates that is always the service account the
	// approver picked: it is the certificate's sole principal, so ssh
	// cannot present the certificate as anyone else. Substituting it means
	// the recipe can be pasted as printed rather than edited first.
	//
	// A server older than the field reports no account, and there is
	// nothing here to derive one from, so the placeholder stays — an
	// operator editing "USERNAME" is a better outcome than a recipe that
	// silently matches nothing.
	matchUser := "USERNAME"
	if enrolled.serviceAccount != "" {
		matchUser = enrolled.serviceAccount
	}

	fmt.Fprintln(out, "\nTo automatically refresh the certificate from ssh_config before each connection add to your ~/.ssh/config")
	fmt.Fprintf(out, "  Match user %s exec 'ssoossh service retrieve --code %s --key %s'\n", matchUser, code, keyAbs)
	fmt.Fprintf(out, "    IdentityFile %s\n", keyAbs)
	fmt.Fprintln(out, "    IdentitiesOnly yes")
	fmt.Fprintf(out, "\nNo CertificateFile line is needed - ssh derives %s from\n", certAbs)
	fmt.Fprintln(out, "IdentityFile's name, which is why the three names above are not negotiable.")
	fmt.Fprintln(out, "Match exec runs before ssh reads the key files, so this needs no agent.")
	fmt.Fprintln(out, "\nYour certificate will be automatically updated if it is expired or will expire within 1 minute.")
	fmt.Fprintln(out, "This can be changed by adding --grace <time> to the retrieve call, or forced every time with")
	fmt.Fprintln(out, "--force. <time> is a number followed by s=seconds, m=minutes, or h=hours.")
	if enrolled.expiresAt.IsZero() {
		fmt.Fprintln(out, "\nThe code is reusable, so that is safe to run from cron or a systemd timer.")
	} else {
		fmt.Fprintf(out, "\nThe code is reusable until %s, so that is safe to run from cron or a\n",
			enrolled.expiresAt.Local().Format("2006-01-02 15:04:05 MST"))
		fmt.Fprintln(out, "systemd timer. Enroll again before then to keep the job running.")
	}
	fmt.Fprintln(out, "\nThe code only works with the key it was enrolled against. service retrieve never sends a public")
	fmt.Fprintf(out, "key, so the certificate it returns is always bound to %s and does nothing\n", pubAbs)
	fmt.Fprintln(out, "without the corresponding private key.")
}

// absOrAsGiven renders path absolute for display, falling back to what the
// caller passed. A display path is never worth failing an enrollment over.
func absOrAsGiven(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// fileExists returns true if the file exists, false if it does not, or an
// error if the stat fails for other reasons.
func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// printEnrollmentCodeAndPaths names the three files, absolute so a relative
// --key is unambiguous about where they landed. The certificate is listed
// even when it does not exist yet: the name is fixed by the private key's,
// and knowing it is what lets the operator write the retrieve command.
func printEnrollmentCodeAndPaths(out io.Writer, keyPath string) {
	fmt.Fprintf(out, "\nssh key files are:\n")
	fmt.Fprintf(out, "  Private key: %s\n", absOrAsGiven(keyPath))
	fmt.Fprintf(out, "  Public key:  %s\n", absOrAsGiven(publicKeyPathFor(keyPath)))
	fmt.Fprintf(out, "  Certificate: %s\n", absOrAsGiven(certificatePathFor(keyPath)))
}

// generateServiceKeypair generates a keypair for the enrollment, writing
// the private key to privateKeyPath (0600) and the public key alongside it
// as <path>.pub (0644), and returns the public key in authorized_keys
// form. Neither file is overwritten if it already exists: clobbering a
// private key destroys every certificate that depends on it.
func generateServiceKeypair(cfg *config.Config, privateKeyPath string) (string, error) {
	publicKeyPath := publicKeyPathFor(privateKeyPath)
	for _, path := range []string{privateKeyPath, publicKeyPath} {
		if _, err := os.Stat(path); err == nil {
			return "", fmt.Errorf("%s already exists; remove it or choose another path with --key", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("check %s: %w", path, err)
		}
	}

	algorithm, size, _, err := cfg.ResolveSSHKey()
	if err != nil {
		return "", fmt.Errorf("invalid ssh key configuration: %w", err)
	}

	kp, err := keypair.NewSSHKeypair(algorithm, size)
	if err != nil {
		return "", fmt.Errorf("generate keypair: %w", err)
	}

	publicKey, err := kp.MarshalAuthorizedKey()
	if err != nil {
		return "", fmt.Errorf("encode public key: %w", err)
	}
	privatePEM, err := kp.MarshalPrivateKey()
	if err != nil {
		return "", fmt.Errorf("encode private key: %w", err)
	}

	// Private key first: a public key with no private half beside it is a
	// clearer failure than the reverse.
	if err := writeFileAtomic(privateKeyPath, privatePEM, 0600); err != nil {
		return "", err
	}
	if err := writeFileAtomic(publicKeyPath, []byte(publicKey), 0644); err != nil {
		return "", err
	}

	return publicKey, nil
}

// publicKeyPathFor is the OpenSSH convention: the public key sits beside
// the private key with a .pub suffix.
func publicKeyPathFor(privateKeyPath string) string { return privateKeyPath + ".pub" }

// certificatePathFor is the OpenSSH convention for where a certificate
// belongs relative to its key: id_ed25519 and id_ed25519.pub both give
// id_ed25519-cert.pub.
func certificatePathFor(keyPath string) string {
	return strings.TrimSuffix(keyPath, ".pub") + "-cert.pub"
}

// enrolledCode is what an approved enrollment turned out to be: the code
// itself plus the two things the operator cannot see from the terminal —
// which account the approver picked, and when the code stops working.
//
// serviceAccount and expiresAt are both optional. A server older than the
// fields sends neither, so every reader must treat the zero value as "not
// reported" rather than as an answer.
type enrolledCode struct {
	code           string
	serviceAccount string
	expiresAt      time.Time
}

// enrollmentOutcome extracts the enrollment from a resolved service
// request. Unlike ssh login's checkOutcome, the outcome this path wants is
// "enrolled" — the server mints a code at approval, and the certificate
// itself is only issued later when `service retrieve` redeems it.
func enrollmentOutcome(result *api.CertificateResult) (enrolledCode, error) {
	if result == nil {
		return enrolledCode{}, errors.New("the enrollment request resolved with no outcome")
	}

	switch result.Status {
	case api.StatusEnrolled:
		if result.Code == "" {
			return enrolledCode{}, errors.New("the request was enrolled but no code was delivered; run 'ssoossh service enroll' again")
		}
		enrolled := enrolledCode{code: result.Code, serviceAccount: result.ServiceAccount}
		if result.ExpiresAt != nil {
			enrolled.expiresAt = *result.ExpiresAt
		}
		return enrolled, nil
	case api.StatusDenied:
		return enrolledCode{}, errors.New("the request was denied, so no enrollment was created")
	case api.StatusExpired:
		return enrolledCode{}, errors.New("the request expired before anyone approved it; run 'ssoossh service enroll' again")
	case api.StatusFailed:
		return enrolledCode{}, errors.New("ssoosshd could not create the enrollment; check the server logs, then run 'ssoossh service enroll' again")
	default:
		return enrolledCode{}, fmt.Errorf("the server reported an unrecognized outcome %q", result.Status)
	}
}
