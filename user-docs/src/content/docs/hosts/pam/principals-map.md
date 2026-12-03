---
title: The principals map
description: Which certificate principals may assume which local account, and why a host almost always needs the file.
sidebar:
  order: 6
---

The file named by `pam_ssoossh`'s `principals-map` argument maps each local
account to the certificate principals allowed to authenticate as it. It is
consulted by the third of the module's four checks, it is root-owned on the
host, and it is what makes "this person may become root here" a statement
about this machine rather than about every machine that trusts the CA.

## Why a host needs it

A certificate's principals are set by `ssoosshd` and, for a PAM or console
request, carry the identity of the person who **approved** it -- their username
as the identity provider spells it, and any further accounts the server records
them as holding. They never carry the local account that was asked for: that
value comes from an unauthenticated caller, so the server shows it to the
approver and writes it to the audit record, and nothing else.

So the map is what authorizes the two to match. A host whose local accounts are
not spelled exactly like the identity provider's usernames needs this file for
anyone to log in at all, and a host that wants `alice` to be able to become
`deploy` needs it too. The module treats the file as optional; a deployment
rarely can.

## Format

A fixed subset of YAML, read without a YAML library -- everything the module
links is mapped into `sudo`. What is accepted:

```yaml
# extra principals that may become each account, besides its own name
alice:              # a local account, at the start of the line
  - alice           # a principal allowed to assume it
  - admin           # indentation is free; "- " marks an item
bob: [bob, ops]     # a flow sequence on the account's own line
carol:              # adds nothing: carol is still reached by a certificate named carol
dave: ~             # null and ~ mean the same as nothing
```

Comments start with `#` and run to the end of the line. Account names and
principals may be wrapped in matching single or double quotes, which are
stripped.

Escapes are not interpreted: a quoted value containing a backslash, a quote of
the same kind, or -- inside a flow sequence -- a comma, is rejected rather than
guessed at. Anything else YAML allows is a parse error: nested mappings,
anchors, multi-line scalars, multiple documents, a key appearing twice.

Matching is exact and case-sensitive on both sides.

### Limits

Up to 64 principals per account, each up to 127 bytes. Only the entry for the
account being authenticated is kept, but the whole file is parsed and validated
on every attempt, because a malformed line anywhere decides whether the map
loads at all.

## Semantics

| State | Behaviour |
| --- | --- |
| The account's own name is a certificate principal | Passes check 3, whether or not a map is configured or loaded. |
| The map loads | Adds the principals listed under the account being authenticated. A certificate passes check 3 when one of its principals is the account name or is listed under that account. |
| No map is configured, or it cannot be loaded | Only the account name passes. |

Three consequences worth stating plainly:

- **The map adds principals; it never removes the account's own name.** An
  account with no entry, or an entry with nothing under it, behaves exactly as
  it would with no map at all. The map cannot keep an account out. Use the
  tools that do: whether the account exists, `sudoers(5)`, `pam_access(8)`, and
  [`cert_options.pam.require`](/ssoossh/reference/config/cert_options/pam/#require),
  which limits who may approve a PAM request at all.
- **A failure to load loses only the extra principals.** A mistyped path or a
  bad edit withdraws the mapped identities and leaves the account-name rule in
  place. It cannot open access that the file did not grant. Grep for the warning
  if a mapped person is refused after a config change.
- **That is also why the parser is strict.** A file that parses one way here
  and another way elsewhere would change policy silently.

## How check 3 decides

```mermaid
flowchart TD
    accTitle: How pam_ssoossh decides check 3, the principal check
    accDescr {
      The local account name is checked first: if it is one of the certificate's
      principals, the check passes to check 4. Otherwise, if a principals map
      is configured and loads, the certificate passes when one of its
      principals is listed under the account's entry. A map that is missing or
      fails to load is a warning, and the check then rests on the account name
      alone. Failing both denies with PAM_AUTH_ERR.
    }
    A["Check 3: principal"] --> C{"Is the local account name one of the certificate's principals?"}
    C -- yes --> P["Pass, on to check 4"]
    C -- no --> B{"principals-map configured and loaded?"}
    B -- "configured, did not load" --> W["Log a warning"]
    W --> F["Deny: PAM_AUTH_ERR"]
    B -- no --> F
    B -- yes --> E{"Is one of the certificate's principals listed under the account's entry?"}
    E -- yes --> P
    E -- no --> F
```

## Examples

A host where the identity provider's usernames are e-mail local parts and two
people share an operations account:

```yaml
# /etc/ssoossh/principals.yaml
alice:  [alice]
bob:    [bob]
deploy: [alice, bob]
root:              # adds nothing: root is reached only by a certificate named root
```

### A shared deploy account

```yaml
deploy: [alice, bob]
```

Either of them can approve their own `sudo -u deploy` or `su - deploy`, and the
audit trail names which one did. There is no shared secret to rotate when one
of them leaves; removing them from the identity provider or from this line is
the whole change.

### root with an extra principal

```yaml
root: [alice]
```

This lets a certificate whose principal is `alice` become root, and it does
not stop a certificate whose principal is `root` from doing so. An account name
is always accepted, so an empty `root:` entry does not keep root out. To keep
root out of ssoossh, leave the module off the `su` and `sudo` stacks that reach
root, limit who may approve requests with
[`cert_options.pam.require`](/ssoossh/reference/config/cert_options/pam/#require),
or use `sudoers(5)` and `pam_access(8)`.

### An su target account rule

`su` sets `PAM_USER` to the account being switched **to**, so the entry that
matters is the target's:

```yaml
# alice may `su - deploy`.
deploy: [alice]
```

The caller's own entry is irrelevant to an `su`. The entry only adds: a
certificate whose principal is `deploy` still passes for `deploy`, with or
without this line, and `alice` gets an extra route in without losing any.

## Deploying the file

- Owned by root, readable by the users of the services that load the module,
  which for `sudo`, `sshd` and `login` means root alone.
- `/etc/ssoossh/principals.yaml` is the path the shipped examples use. Nothing
  in the module fixes it; it is whatever `principals-map=` names.
- It is read and validated on every attempt, so an edit takes effect on the
  next login. Nothing needs restarting.
- Push it with configuration management like any other root-owned policy file,
  and template the per-host part -- the extra principals for `root` on `db07` are
  not the same list as on `web01`.
- Check it after every push. A file the module cannot read or parse is not a
  denial: it falls back to requiring the certificate to carry the local account
  name, so the host keeps authenticating while every mapping in the file is
  ignored. `ssoossh host mapping list --file <path>` exits non-zero on a file
  that will not load, and 0 on no file at all, which makes it the check to run
  after templating. See
  [checking the mapping actually loaded](/ssoossh/hosts/sshd-trust/#checking-the-mapping-actually-loaded).

:::note
`sshd` does not read this file, but it reads the same format. `sshd` maps
principals through `AuthorizedPrincipalsFile` or
`AuthorizedPrincipalsCommand`, and `ssoossh host principals` answers the
latter from a file in exactly this format, written by `ssoossh host mapping`.
Pointing both at one path therefore works and is a deliberate choice; keep
them separate when `sudo` and `ssh` should authorize different people for the
same account. See
[answering with a command](/ssoossh/hosts/sshd-trust/#answering-with-a-command).
:::
