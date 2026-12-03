package service

import (
	"fmt"

	"github.com/mnestor/ssoossh/internal/forcecommand"
	"github.com/mnestor/ssoossh/server/utils/errorresponses"
)

// checkRequestedForceCommand refuses a request whose force-command cannot be
// granted as sent. A command is a restriction, so it is refused rather than
// trimmed: dropping it would issue a wider certificate than the caller asked
// for. Only service certificates carry one, and only in a shape the approval
// page, the audit log and email can show faithfully. Which command is not
// judged: the enroller names it and the approver decides, see
// https://mnestor.github.io/ssoossh/concepts/service-certificates/#restricting-what-its-certificates-run.
func checkRequestedForceCommand(policy *certTypePolicy, p NewCertRequestParams) error {
	cmd := p.RequestedOptions.ForceCommand
	if cmd == "" {
		return nil
	}
	if !policy.forceCommandEligible {
		return &errorresponses.InvalidRequestError{
			Reason: fmt.Sprintf("force-command is issued only on service certificates, not %s", p.Type),
		}
	}
	if err := forcecommand.Validate(cmd); err != nil {
		return &errorresponses.InvalidRequestError{Reason: err.Error()}
	}
	return nil
}
