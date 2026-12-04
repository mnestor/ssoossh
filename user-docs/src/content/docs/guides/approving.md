---
title: Approving in the browser
description: "What the ssoossh web UI shows you: the approval page, your history, service codes, and your preferences."
sidebar:
  order: 4
---

Every certificate ssoossh issues is approved by a human in a browser. This page
is the tour of what you see there: signing in, the approval page itself,
confirming a console login by code, your own history, and the preferences that
decide which emails you get. It ends with what an administrator can do to your
account, since that is the other thing the web UI holds.

For the layout of the UI itself -- the rail, where each page lives, and the
detail pages you can link to -- see [The web UI](/ssoossh/guides/web-ui/).

## Signing in

The client prints an approval URL and waits. Opening it takes you through your
identity provider; the server never sees a password. If you are not signed in
when you open the link, you land on the sign-in screen first, including any
consent notice the deployment sets, and come back to the request afterwards.

The URL can be opened in any browser, including one on a different device from
the machine running `ssh`. The browser's address does not affect the
certificate: the lifetime policy is judged on the address the client's request
came from.

```mermaid
sequenceDiagram
    accTitle: Signing in to approve a request
    accDescr {
      The approver opens the approval URL. The server sends an authorization
      request to the OIDC provider and receives identity claims back, trims
      the requested options to what configuration permits, applies the
      lifetime policy, and renders the approval page. The approver approves or
      denies.
    }
    autonumber
    actor User
    participant Browser
    participant Server as ssoossh server
    participant IdP as OIDC provider

    User->>Browser: open the approval URL
    Browser->>Server: authorization request
    Server->>IdP: OIDC authentication
    IdP-->>Server: identity claims
    Server->>Server: trim options to config,<br/>apply lifetime policy
    Server->>Browser: approval page
    User->>Browser: approve or deny
```

## The approval page

The page does two things and nothing else: it shows what would be granted, and
it records one decision. The certificate itself never appears here -- it is
signed asynchronously and delivered to the waiting client over its own stream.

Loading the page is itself the claim on the request. A second person opening
the same link is refused before any button exists to click.

![The approval page for a user certificate in the Advanced view: a Pending chip and the request ID, the principals to include as toggle chips, the account, command, host and machine ID, platform, client and process ids the client reported, the lifetime, the requesting and registered addresses, the deadline, the public key, the extensions with three struck through as not permitted, a "Less than was requested" notice, a warning to approve only a request you started yourself, and Deny and Approve buttons](../../../assets/screens/approve-user.png)

<p class="screen-caption">A user certificate request. Everything under "reported by the client" is what the requesting machine said about itself. The struck-through entries are what this server's policy removed, and the notice at the bottom says so before you decide.</p>

What the page shows depends on the certificate type, but the shape is constant:

- **Principals** -- which of your accounts the certificate will name. For a
  user, PAM, or console request you pick them from your own accounts as toggle
  chips. The chips start at the accounts you last approved a request of the
  same type with, in this browser, where the request offers them. With nothing
  remembered, a PAM or console request starts at the local account being acted
  as, when you hold it, because that is the account the host will match
  against, and a user request starts at your username. What you approve with
  is remembered on **Approve**, never on Deny; untick a chip to change it. A
  remembered selection only fills in the chips: nothing is approved until you
  press Approve.
- **Valid for**, **Requested at**, **Approvable until** -- the certificate's
  lifetime and the deadline on the decision itself.
- **Requested from** and the client's registered IPs -- where the request came
  from.
- **Extensions this certificate will carry** and **Critical options** --
  what was asked for, with anything server policy trimmed struck through, so
  you see the narrowing before you approve rather than after.
- **Public key** -- the key being certified.
- A **Decision record** once a decision exists: the outcome, who made it, from
  which address, and when.

A PAM request is titled "Approve a PAM authentication" and describes a single
`sudo` (or other PAM) call, not an SSH session. A console request is titled
"Approve a console login" and describes an interactive session at the machine's
console. Both show the machine, terminal, and account claimed by the caller,
clearly labelled as self-reported by an unauthenticated machine. A console
request that also reports a remote host is flagged outright, because a console
has nobody connecting to it over the network.

For a service enrollment, you also pick which of your service accounts the code
mints for, and may set a notification address for it. See
[Service accounts](/ssoossh/guides/service-accounts/).

### The simplified approval page

With the heading's switch on **Simplified** (see
[Simplified and Advanced](/ssoossh/guides/web-ui/#simplified-and-advanced)),
the page opens with one line instead of the description and the account,
command, host and address rows: three tiles reading **Who** (the account and
the address the request came from, such as `root@10.0.0.5`), **Runs** (the
command) and **On** (the machine), with a reminder that the client reported
them and to approve only a request you just ran. Below that come the
principals, the claimed service, terminal, remote host and invoking user, how
long the certificate is valid for, the extensions it will carry, any
warnings, and the buttons.

The deadline is not shown until its last minute, when **Expires in 0:42**
counts down beside the buttons. A request that expired before anyone approved
it says so and tells you to run the client again.

### Choosing extensions on a service enrollment

Where the deployment configures
[`cert_options.service.extensions`](/ssoossh/reference/config/cert_options/service/#extensions),
a service enrollment's extensions appear as toggles, the same chips the
principal picker uses.

Three things about them are worth knowing, because this is the one place an
approver can grant more than was asked for:

- **They start at what the enrollment requested**, not at everything on offer.
  Approving without touching them grants exactly the request -- which for an
  enrollment made without `--extensions` is nothing at all. Configuring the
  setting makes toggles available; it does not by itself change what an
  untouched approval grants.
- **You may add as well as remove**, up to the configured list. Nothing
  outside it can be selected or granted, whatever is ticked.
- **No extensions is a valid answer.** Unlike principals, an empty selection
  approves normally. A service certificate carrying no extensions is the
  ordinary posture for an unattended account.

What you choose is fixed at approval and stored on the enrollment. Every
certificate the code later mints carries that set -- redemption replays the
decision rather than recomputing it, so nothing changes underneath the job
between one retrieval and the next.

### Source addresses on a service enrollment

Where the deployment enables them, a service enrollment shows one table of the
addresses the request carried, with two columns that say where the job may use
the code from:

- **Pin** (the certificate pin). Every certificate the code produces is
  written with the `source-address` option, and the target host's sshd refuses
  it from any other address. Choose the addresses the job connects from. Behind
  NAT these are the addresses the client reported, not the one this server saw.
- **Lock** (the retrieval lock). This server refuses a redemption from any
  address outside the checked ones. Choose the address this server saw the
  request come from. A refused attempt is logged and the account's holders are
  told (see
  [`notify_on_refused`](/ssoossh/reference/config/cert_options/service/#source_addressretrievalnotify_on_refused)).

The table is one row per address, grouped under the network the host reported
it on, shown as the network's masked form such as `10.1.1.0/24`. An address
reported with no network is a row on its own. The observed address is marked
"seen by this server", and an IPv6 temporary (privacy) address the host
reported is marked "rotating". Each column has a checkbox per address:

- **Pin** starts checked on every stable address the host reported with a
  network, and on any address this server did not see. The address seen here
  starts unchecked unless the host also reported it with a network. A rotating
  address always starts unchecked.
- **Lock** starts checked only on the address this server saw, even when it is
  rotating.

The client leaves out deprecated IPv6 addresses, which the host no longer
connects from. It reports temporary ones apart on Linux and macOS. On Windows
it can tell deprecated addresses but not temporary ones, so they show as
stable.

A rotating address is replaced within about a day, and macOS, Windows and most
Linux desktops start new IPv6 connections from it. A pin or lock on that
address, or on the host's stable IPv6 address, stops matching the host's IPv6
connections once it rotates. A group that holds one says so, and points to the
**whole subnet** when the deployment allows one wider than a single host.

A checked address is sent as its own host network (`/32` or `/128`) unless the
deployment's `default_prefix` widens it. A row group's **whole subnet** checkbox
sends the subnet instead, with an editable CIDR, which is the fix for a group
marked rotating. The widest network you can pick is set by `max_expansion`,
and `allowed_networks` can narrow it further. When `max_expansion` is a single
host (`/32` or `/128`), or `default_prefix` already sends the whole subnet,
there is no checkbox. A long group shows three addresses
and the one seen here until you press its **Show N more** button.

Under the table, each column says how many networks it will send, or what an
empty column means: certificates work from any address, or the code can be
redeemed from any address. **Approve** waits, with the reason beside it, when a
column needs a fix: an entry the server would refuse, too many networks
(`max_entries`), or no network in a column the deployment marks required.

The choice is frozen at approval, like the extensions. Changing it means a new
enrollment. A column appears only when the deployment turns it on. In a column
the deployment marks optional, approving with nothing checked leaves that axis
unrestricted.

![The approval page for a service enrollment in the Advanced view: the requested lifetime, the address the request came from and six registered networks, the public key, an extension struck through as not permitted, an account picker set to svc-deploy and a notification address field; then a Source addresses table with Pin and Lock columns, grouping addresses under 203.0.113.0/24 and 2001:db8:4f2a:10::/64, each group with a whole-subnet row, the address seen by this server checked in both columns, three IPv6 addresses checked for Pin, a "Show 2 more" button, and summaries of 6 networks to pin and 1 to lock; then the warning to approve only an enrollment you ran yourself, and Deny and Approve buttons](../../../assets/screens/approve-service.png)

<p class="screen-caption">A service enrollment with both columns on. The address this server saw is pinned and locked; the other reported addresses are pinned only. The whole-subnet rows stay unchecked until you choose to widen.</p>

### Approve or deny

Both record a decision, and the decision is final for that request. Neither
asks you to confirm: the page itself is the review. Denial resolves the
waiting client cleanly rather than leaving it hanging; a request nobody
decides expires on its own.

An administrator cannot approve someone else's request. Approval is bound to
the identity that claimed the request, and there is no override.

## Confirming a console login

A machine with no browser -- a physical tty, a serial console, a BMC or KVM
viewer -- cannot print a URL anyone will transcribe. It shows an
eight-character code instead, written like `K7M4-QP2X`.

Sign in, open **Console login** in the navigation, and type the code. There is
also a `/c/<code>` shortcut a phone can open directly; it shows the code and
asks whether it is the one on the screen in front of you before it goes any
further, because a link, unlike a code on a screen, can be sent to anyone.
Resolving a code requires a session, so an unauthenticated caller can never
turn a code into a request, and resolving it claims the request: a second
person typing the same code is refused.

Only ever enter a code from a screen you are standing at. A code someone reads
or sends to you is a login on their machine, carrying your accounts.

![The Console login page: a single code field showing the K7M4-QP2X placeholder, a note that case does not matter and that I, L and O count as 1 and 0, and a Continue button](../../../assets/screens/console.png)

<p class="screen-caption">Console login. The code is eight characters in two groups; the alphabet leaves out the letters that look like digits.</p>

The code is a control, not a convenience. You are approving a login for
whoever is at that machine, and the certificate carries *your* identity, not
theirs. Anyone who wants to borrow your access has to reach you and talk you
through typing a code read off a console you cannot see, so treat an
unexpected request to approve one as exactly that. The page names the machine,
the service, the terminal and the account before you confirm.

## Your history

Three destinations in the rail hold your own history. Your account page is
not among them: it sits in the drop-up behind your identity at the bottom of
the rail, with preferences and sign-out.

| Page | What it holds |
| --- | --- |
| **Dashboard** | Your recent certificates, newest first |
| **History** (`/logs/me`) | Your full certificate history: search, then filters for type, status and outcome |
| **Service codes** | The service accounts you hold, then the codes approved for each |
| **Account** (identity drop-up) | Your identity, the accounts you can mint certificates for, your service accounts, and your groups |

![The History page: a search box, type filter chips for All, User, Service, PAM and Console, status chips for Any, Valid and Expired, outcome chips for Approved, Denied and Both, then a list of certificate rows each leading with user@host or an address, followed by what was issued and its lifetime, the principals, and an approved mark](../../../assets/screens/history.png)

<p class="screen-caption">History. Every row leads with where the certificate came from, then what was requested and for how long, the principals it carries, and the decision.</p>

A row leads with where the certificate came from: the `user@host` the client
reported for an interactive request, or the address a service certificate was
actually fetched from, falling back to the key ID. The row is a link to the
certificate's own page, `/certs/<id>`, which can be reloaded and shared and
carries a back chip to the list it was opened from.

A search or filter that matches nothing says so and offers **Clear filters**,
which is different from a history that is genuinely empty.

Each certificate is traceable to what produced it. A service certificate links
back to the code it was redeemed from and shows where it was fetched from,
which is a different fact from the approval's source address -- that one
belongs to the human who approved the code and is identical on every
certificate the code mints.

The **Service codes** view never shows a code. It lists the accounts you hold
and, inside each, the codes approved for it. A code's own page shows what a
redemption grants, the code's **valid period** with the time remaining, who
holds the account, and a redemption history naming each fetch's address and
serial; at Simplified it hides the holders and shows the latest five
redemptions instead of the full log. Every holder of an account sees its codes,
whoever approved them, and every holder can end one early with **Expire this
code**, which asks for a reason and records it. There is no endpoint that
returns a code: it exists on the wire exactly once, in the output of the
`service enroll` that created it.

![The Service codes page: two service account rows, svc-backup and svc-deploy, each with its live code count, when the soonest expires and when one was last redeemed, and an Active badge](../../../assets/screens/service-codes.png)

<p class="screen-caption">Service codes, at the account level. Opening an account lists its codes; opening a code shows what it hands out and who can see it. See [Service accounts](/ssoossh/guides/service-accounts/) for that page.</p>

## Preferences

**Preferences**, in the drop-up behind your identity in the rail, holds two
sections: how much detail the approval and detail pages show, and which
notification emails you receive and how much they carry. There is no Save
button: every setting saves the moment you change it, and a setting that is
still saving is dimmed. If a save fails, the setting switches back and says
"Not saved:" and the reason beside it. If your session has expired, you are
sent to sign in instead.

### Display

The **Display** section sets the level the approval page and the
certificate and service code pages open at: **Simplified** or **Advanced**
(see [Simplified and Advanced](/ssoossh/guides/web-ui/#simplified-and-advanced)).
It takes effect at once and is saved to your account, so it follows you to any
browser. The switch in each of those pages' headings is the
same setting. Your first sign-in picks it: Advanced for SOC and admin,
Simplified for everyone else.

### Email notifications

Email is optional and off unless the deployment turned it on. When it is on,
this is where you choose which kinds you receive, one switch per kind, in two
groups: **Service codes** and **Certificates issued to you**. Admins also see
an **NSS directory** group, whose kinds are about directory changes awaiting
an admin's decision.

![The Preferences page: a Display card with the Simplified or Advanced switch for the web pages; then an Email notifications card showing the address they are sent to, a Simplified or Advanced email detail switch, and ten toggles grouped under Service codes, Certificates issued to you and NSS directory (shown to admins only), each with a sentence saying when it is sent](../../../assets/screens/preferences.png)

<p class="screen-caption">Notification preferences. The page names the address the deployment will use, and says under each kind what would trigger it.</p>

| Notification | Default |
| --- | --- |
| Service code created | on |
| Service code redeemed | on |
| Service code expiring | on |
| Expired service code used | on |
| Service code used from a blocked address | on |
| User certificate issued | **off** |
| PAM certificate issued | **off** |
| Console certificate issued | **off** |

The three "was this you?" kinds default off because they are one message per
login, per `sudo`, and per console login respectively. They are separate kinds
so someone who runs `sudo` forty times a day can keep the login signal without
drowning in the rest. Nothing turns them on for you.

**Email detail** sets how much each message carries. Simplified sends what you
need to recognise the event and act: what happened, when it stops being valid,
where it was requested and approved from, and a link to the page where you can
act on it. Advanced adds a Details section with key IDs, serials and
certificate options. It is separate from the Display level. Your first
sign-in sets it the same way: Advanced
for SOC and admin, Simplified for everyone else. A service code's own
notification address has no account behind it and always gets Simplified.

Your choice is read at delivery rather than when the event happens, so opting
out also stops something already queued. In a service-account fan-out each
holder's own choice gates only their own copy.

Two things stop delivery regardless of the toggles, and the page says so: mail
being disabled server-side, and an identity whose provider releases no email
address.

The enrollment code is in no message and must not be added to one.

## What administrators can do to your account

Roles come from OIDC groups named in the server's configuration, not from a
database flag, and they fail closed: an unset group authorizes nobody. The
directory never grants a role. With
[`ldap.authoritative_role_groups`](/ssoossh/reference/config/ldap/#authoritative_role_groups)
on, a role group counts for a directory-linked account only while the latest
directory read still lists it, so a sync can take a role away between logins.

| Role | Can do |
| --- | --- |
| **Auditor** | View certificate history across all users, every service enrollment, the users list and the audit log |
| **SOC** | Everything an auditor can do, plus disable and re-enable a user and expire any service enrollment early (a holder can already expire the codes of an account they hold, with no role at all) |
| **Admin** | Everything above, plus the deployment-wide operations: the effective server configuration (a fixed, chosen set of fields, never secrets), diagnostics, claims echo, and the directory sync and probe |

Admins inherit SOC and auditor access, and SOC inherits auditor access. The
fleet key admin role (`admin.nss_key_group`) sits outside that chain: it
manages every NSS fleet key, and admins hold it too.
Whoever can disable an account can also re-enable it.

**Disabling** takes effect immediately and is fail-closed at login: a transient
database error denies rather than admits. A session that is already open ends on
its next request, so a disabled account cannot keep approving in a browser tab it
signed in to earlier. Certificates already issued stay valid until they expire:
ssoossh never stores them, so there is nothing to revoke. A reason is required
and is recorded; you land on a page that can carry an operator-set message and
contact address.

Disabling does exactly that and no more. Service enrollments you approved keep
working, because they belong to their service accounts rather than to you, so
unattended jobs keep running and the account's other holders keep control.
**Re-enabling** restores your ability to authenticate; enrollments that already
expired are not restored, and it too records a reason.

What no role can do is approve someone else's request, raise a policy ceiling,
grant admin, or alter the audit trail. A compromised web tier can deny service;
it cannot widen access.

## Where to go next

- [The web UI](/ssoossh/guides/web-ui/) -- the rail, where each page lives,
  and the detail pages you can link to.
- [Service accounts](/ssoossh/guides/service-accounts/) -- the enrollment you
  approve on this page, from the other end.
- [Diagnostics](/ssoossh/guides/diagnostics/) -- when the client never reaches
  the approval page at all.
- [User FAQ](/ssoossh/guides/faq/).
