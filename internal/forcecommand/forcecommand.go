// Package forcecommand checks the shape of a service certificate's
// force-command, the one rule the client and ssoosshd share. It judges only
// format, never which commands are acceptable: the enroller names the
// command and the approver approves it as sent, see
// https://mnestor.github.io/ssoossh/concepts/service-certificates/#restricting-what-its-certificates-run.
package forcecommand

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxLen bounds a command in bytes. sshd logs at most 900 bytes of a forced
// command; anything much longer is no longer readable on the approval page
// either.
const MaxLen = 1024

// Validate refuses a command that cannot be shown and stored faithfully.
// Control characters are refused because sshd runs the command through the
// account's shell, where a newline starts a second command that the approval
// page, the audit log and email would not show as one.
func Validate(cmd string) error {
	if strings.TrimSpace(cmd) == "" {
		return errors.New("force-command is empty")
	}
	if len(cmd) > MaxLen {
		return fmt.Errorf("force-command is longer than %d bytes", MaxLen)
	}
	if !utf8.ValidString(cmd) {
		return errors.New("force-command is not valid UTF-8")
	}
	for _, r := range cmd {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("force-command contains a control character (U+%04X)", r)
		}
	}
	return nil
}
