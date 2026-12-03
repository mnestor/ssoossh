# Service certificate force-command

**Status: proposed (mnestor/ssoossh#317). Nothing built.** Repository anchors
were verified against `cd35b21e` (2026-12-03), OpenSSH behaviour against
openssh-portable `7eb0ba1cbe` (master, 2026-11-30). Both will drift.

## What this proposes

The person enrolling a service names the command its certificates are forced
to run, and the approver approves that command exactly as sent or denies the
request:

```sh
ssoossh service enroll --force-command '/usr/local/bin/backup --nightly'
```

- The client proposes the command. The enrolling host is where the job is
  defined and tested, so that is where the command is written.
- The approval page shows it read-only. The approver approves or denies; they
  cannot edit it, add one, or remove it.
- The command is fixed at approval, like the source-address pin and the
  retrieval lock, and every certificate the enrollment produces carries it as
  the `force-command` critical option.
- ssoosshd does not bound the command by configuration. The enroller and the
  approver decide; the server records and delivers what they agreed.
- Service certificates only.

## What exists today (verified)

Most of the path is already built; one function throws the value away.

| Piece | Where | State |
| --- | --- | --- |
| Wire field | `internal/apitypes/apitypes.go:113` `RequestedOptions.ForceCommand` | exists, part of the request body |
| Request intake | `server/controller/certrequests.go:171` | copies it into the service-layer options |
| Narrowing at approval | `server/service/certtypepolicy.go:145` `narrowRequestedOptions` | **drops it**: the result carries only `Extensions` and `NoTouchRequired` |
| Why it drops it | `server/service/certrequest.go:880` (Approve doc comment) | "granting an unbounded client-requested critical option would violate the same hard constraint" |
| Enrollment storage | `server/service/enrollment.go:150`, `:963` | the option set is a JSON column (`OptionSet`); a new field round-trips with no schema change |
| Signing | `server/signer/sign.go:118` `permissionsFor` | writes `force-command` when the job carries it |
| Issued record | `server/service/signreply.go:455` | records the granted command |
| Emails | `server/notify/notify.go:258`, `:626` | `.ForceCommand` already documented for templates |
| Approval diff | `frontend/src/lib/approval.ts:59-86` `criticalOptionDiff` | shows a requested command struck through as trimmed |
| Simplified approval page | `frontend/src/lib/components/ApprovalView.svelte:460-467` | hides critical options unless one was trimmed |
| Client | `client/cmd/service_enroll.go:62` | `--extensions` only; no way to ask for a command |
| `ssh inspect` | `client/cmd/ssh_inspect_test.go:22-35` | already prints `force-command=` |

So today a direct API caller that asks for a command gets a certificate with
no command: wider than it asked for. The page shows the command struck
through, so the approver can see it, but the certificate is issued anyway.

## How sshd treats the option (verified in openssh-portable)

These facts set what the feature can promise, and what the docs must say.

- **The command runs through the account's shell.** `do_child` executes
  `$SHELL -c "<command>"` (`session.c:1674-1681`). The client's own command,
  if it sent one, is available to the forced command as
  `SSH_ORIGINAL_COMMAND` (`session.c:1143`).
- **`internal-sftp` skips the shell.** A forced `internal-sftp` runs the SFTP
  server inside sshd and never starts the login shell or the rc files
  (`session.c:650-652`, `:1605-1635`). On an account whose shell is
  `nologin`, such a certificate reads and writes files that an unrestricted
  certificate could not reach.
- **Forwarding is separate.** TCP forwarding is governed only by
  `permit-port-forwarding` (`serverloop.c:455`, `:502`), whatever the command.
  `~/.ssh/rc` still runs before a certificate's forced command when
  `permit-user-rc` is granted; only an sshd_config `ForceCommand` skips it
  (`session.c:1171-1173`).
- **sshd_config wins.** A `ForceCommand` in sshd_config replaces the
  certificate's command with no error (`session.c:638-645`).
- **A principals-file `command=` must match exactly.** When both the
  certificate and the `AuthorizedPrincipalsFile`/`Command` line set a command,
  sshd allows the login only if the two strings are identical, and otherwise
  refuses it with "forced command options do not match" (`auth-options.c`,
  `sshauthopt_merge`; called from `auth2-pubkey.c:628`).
- **One per certificate.** A certificate with two `force-command` options is
  rejected (`auth-options.c:133-137`).

## Design

### Client

`ssoossh service enroll --force-command <cmd>` sets
`RequestedOptions.ForceCommand`. The client checks the format (below) before
sending and prints the command in its "waiting for approval" output, so the
enroller can compare it with what the browser shows. `service retrieve`
sends nothing new: the command is already fixed on the enrollment.

`ssh login`, PAM and console requests never send one.

### Format check (not policy)

Both the client and ssoosshd reject a command that is empty after trimming
spaces, is longer than 1024 bytes, is not valid UTF-8, or contains a control
character (U+0000-U+001F, U+007F). This keeps the value printable in the
approval page, the audit log and email, and keeps a newline from turning one
command into two. It says nothing about which commands are acceptable.

### Server

- **Request intake.** A user, PAM or console request that carries
  `force_command` is refused with 400 at creation: those types never issue
  one, and silently dropping it would issue a wider certificate than asked
  for. A service request is accepted with the command as sent, once it passes
  the format check.
- **Narrowing.** `narrowRequestedOptions` keeps `ForceCommand` for the service
  type only, alongside the existing `noTouchEligible` switch
  (`certtypepolicy.go:51`). The lifetime engine and source policy do not touch
  it; the operator docs already say "which command" is not a property of a
  network.
- **Approval.** The approver's only choices are approve and deny. The approval
  selection (`webtypes`, next to `SourceAddressPin`, `webtypes.go:168`) gains
  no field: nothing about the command is chosen in the browser.
- **Storage.** The granted command goes into the enrollment's `OptionSet` JSON
  with the rest of the granted options. No migration.
- **Retrieval.** Unchanged: the signing job is built from the stored option
  set, and `permissionsFor` already writes the option.
- **Audit and notifications.** The approval decision's `GrantedOptions`
  (`server/model/certificate_request_decision.go:97`) carries it, as every
  granted option does. The enrollment-created and certificate-issued emails
  already expose `.ForceCommand`; the default templates show it when set.

### Approval page

- The command appears in the critical options list as granted, not trimmed,
  in monospace, and on the **simplified** page too: it changes what the
  certificate can do, which is what the simplified page exists to show. Today
  that page shows critical options only when one was trimmed
  (`ApprovalView.svelte:460-467`).
- `criticalOptionDiff` already shows a command present on both sides as kept;
  its comment about the command being dropped unconditionally goes.
- No input, no picker, no remove control.

### Other pages

Service code detail (own and admin), the redemption log entries, and
certificate detail show the command where they already list critical
options. `AdminServiceCodeDetail.test.ts:23` already carries one.

### Docs

- `concepts/options-and-lifetime.md:46-48` stops saying the command is dropped.
- The service certificate page gains a section on the command, with the sshd
  facts above as host-admin notes: `ForceCommand` in sshd_config overrides
  the certificate's command; a principals-file `command=` must match it byte
  for byte; forwarding stays governed by the extensions; `internal-sftp`
  bypasses the account's shell.
- `SSOOSSH.md`, service certificates bullet, with the owner's say-so. Proposed
  text: "The enroller may name a force-command; the approver approves it as
  sent or denies the request. It is fixed at approval and is not bounded by
  config."

## Decisions, and the reasoning behind each

- **No config bound.** ssoosshd does not hold an allow-list of commands. A
  command restricts what the holder of an already-approved credential does on
  hosts that already accept it; that is the enroller's and the approver's call,
  and a server-side list would have to track every job on every host.
  The cost, accepted: the one widening case below.
- **The client proposes, the browser approves or denies.** The enrolling host
  is where the command is written and tested. The approval page only decides,
  as the address pickers only choose among the addresses the request carried.
  A command typed at approval time would ship untested, and sshd runs it
  through a shell.
- **Never dropped.** A requested command is granted or the request is
  refused; it is never trimmed. Trimming a restriction issues a wider
  certificate than the client asked for, the opposite of what trimming is for
  everywhere else. This also fixes today's behaviour.
- **Extensions are left alone.** Granting a command does not remove
  `permit-port-forwarding`, `permit-agent-forwarding`,
  `permit-X11-forwarding` or `permit-user-rc`. They stay bounded by
  `cert_options.service.extensions` and by what the enroller asks for with
  `--extensions`, as today. An enroller who wants a command-only certificate
  asks for no forwarding extensions.
- **`internal-sftp` is not special-cased.** It is granted like any other
  command, with no warning on the approval page. The host-admin docs explain
  that it skips the account's shell. **Known risk:** on an account whose
  shell is `nologin`, a certificate forced to `internal-sftp` has file access
  an unrestricted one would not. A host that must prevent this sets
  `ForceCommand` for those accounts in sshd_config, which overrides the
  certificate.
- **Service certificates only.** A user certificate is reused until it
  expires and offered to every host the `Match exec` block covers, so a forced
  command would hijack every interactive session for its lifetime. PAM and
  console certificates never open a session.

## Deliberately rejected

- **An allow-list of exact commands in config.** The owner's call: the server
  does not gate the command (see Decisions).
- **Patterns or prefixes in any bound.** Moot without a bound, but recorded:
  the command goes to `$SHELL -c`, so `/usr/bin/rsync *` would admit
  `/usr/bin/rsync x; curl ... | sh`.
- **Editing in the browser.** See Decisions.
- **Stripping forwarding extensions when a command is granted.** The owner's
  call: extensions keep their existing bounds.
- **Force-command on user certificates.** It would need a separate key and
  certificate per purpose so it does not replace the interactive one; not
  part of this design.

## Sequencing

1. Server: the format check, the 400 for non-service types, keep the command
   for the service type in `narrowRequestedOptions`, and the Approve doc
   comment.
2. Client: `service enroll --force-command`, its format check, and the waiting
   output.
3. Web UI: the approval page (simplified included), the `criticalOptionDiff`
   comment, and the service code and certificate pages.
4. Default email templates show the command when set.
5. Docs: user-docs pages above, `docs/openapi.yaml` description of the field,
   the man page for `service enroll`, and `SSOOSSH.md` with the owner's
   say-so.

Each step ships on its own: steps 1 and 3 with nothing else already make a
direct API caller's command reach the certificate.

## Testing

- **Service layer.** A service request with a command is approved with it
  and the enrollment's option set carries it; a user, PAM or console request
  with one is refused at creation; each format rule refuses its case; the
  command survives a retrieval byte for byte, including quotes and
  `$SSH_ORIGINAL_COMMAND`.
- **Signer.** Already covered by `permissionsFor`; add a case with a command
  and source-address pin together.
- **Client.** The flag reaches the request body; the format check runs before
  any network call.
- **Frontend.** `criticalOptionDiff` shows a granted command as kept; the
  simplified approval page shows it; no control lets the approver change it.
- **e2e, tier 3 (sshd).** A certificate forced to `/bin/echo forced` prints
  `forced` whatever command the client sends; a host with sshd_config
  `ForceCommand` runs its own command instead; a principals line with a
  different `command=` refuses the login.

## Provenance: what was verified and how

- Repository facts: read at `cd35b21e` with `git grep` and the files named in
  the anchors.
- OpenSSH facts: read from openssh-portable `7eb0ba1cbe`, files `session.c`,
  `auth-options.c`, `auth2-pubkey.c` and `serverloop.c`. Line numbers are from
  that commit.
- Not verified: how `ssoossh host check` would read a per-user
  `ForceCommand` from `sshd -T` when it sits inside a `Match` block. Host
  check warnings about overrides are left out of this design for that reason.

## Open questions

- Should `ssoossh host check` warn when sshd_config sets `ForceCommand` for
  an account the mapping covers, since that silently replaces a certificate's
  command? Needs the `Match` question above answered first.
- Should the client's admin locks (`enforce`, platform policy) be able to
  forbid or require `--force-command`, as `forbidden_certificate_extensions`
  does for extensions?
