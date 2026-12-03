
## What This Project Is

- OIDC (+ optional LDAP enrichment) and API endpoint service that runs as a
  systemd service listening on a TCP or file socket
- Decides certificate contents, signs public keys, serves the web UI for
  approval/confirmation/per-user certificate history
- API endpoint provides methods to frontend and client pieces
- CA key sources: inline SSH key (ssh_key), PKCS#11/HSM token (hsm),
  or registry-fetched keys (split mode / multi-instance); signing always
  happens behind a keysource interface, never hardcoded to any single backend
- Full design context (open questions, future plans):
  `https://mnestor.github.io/ssoossh/internals/design-brief/`

## Certificate Rules

- Four types: **User** (interactive SSH; principals from OIDC claims + LDAP
  account identifiers), **Service** (non-interactive, a User-type cert),
  **PAM** (a User-type cert issued for a local PAM authentication),
  **Console** (a User-type cert for an interactive console login, approved
  in the web UI by a typed code;
  https://mnestor.github.io/ssoossh/concepts/console-flow/)
- There is no host certificate type, and no secure host verification to
  justify one (https://mnestor.github.io/ssoossh/project/decisions/). `ssoossh host` is local
  principal-mapping tooling plus a read-only sshd check (`host check`). Do not
  add a host type
- Group membership never appears in a certificate — groups feed the lifetime
  decision only (see https://mnestor.github.io/ssoossh/internals/invariants/)
- `verify-required` is never used; `no-touch-required` only applies to
  enrolled `sk-` keys on the service path, never client-generated keys

## Security-Critical Code Rules

- Never log sensitive data (passwords, tokens, card numbers)
- Validate all inputs at function boundaries
- Require explicit authorization checks before data access
