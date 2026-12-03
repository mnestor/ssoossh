---
title: Startup modes
description: serve, serve api, and sign -- what each process holds, and why the split modes refuse the in-process broker.
sidebar:
  order: 4
---

`ssoosshd` is one binary with three shapes, selected by subcommand. Which one
you want is a question about where the CA private key lives and how many
processes share the work.

## The three modes

| Command | Runs | Requires |
| --- | --- | --- |
| `ssoosshd serve` (or `serve full`) | HTTP server, listener/resolver, in-process signer | nothing extra |
| `ssoosshd serve api` | HTTP server and listener; publishes signing jobs | [`pubsub.backend: nats`](/ssoossh/reference/config/pubsub/#backend) |
| `ssoosshd sign` | the signer only | `pubsub.backend: nats` and a CA key |

**Full mode** is the default and the answer for single-instance deployments,
development, and testing. All components live in one process, and
[`pubsub.backend`](/ssoossh/reference/config/pubsub/#backend) stays at
`gochannel`, an in-process transport that needs no setup. This process holds
the CA key.

**API mode** runs everything except the signer. Signing jobs are published to
NATS for a signer elsewhere to pick up. It needs no CA key and does no
signing, which is the point: the web tier -- the part with an attack surface
-- holds no private key at all. Leave
[`ssh_key`](/ssoossh/reference/config/top-level/#ssh_key) and
[`hsm`](/ssoossh/reference/config/hsm/) out of an API instance's config
entirely, so the key is not on those machines to begin with.

**Signer mode** is only the signing component: a NATS connection and the CA
key. It consumes signing jobs, publishes signed certificates, and announces
its CA public key so the web tier can serve it. It needs no database, no HTTP
listener, and no OIDC or LDAP configuration, so it runs happily on a machine
with restricted network access -- or the machine the HSM is attached to.

Whichever you run, the process announces itself on stdout at startup, and
that one line ignores [`logging.level`](/ssoossh/reference/config/logging/#level)
so a healthy process is never completely silent:

```text
INF ssoosshd is starting type=startup mode=api
```

`mode` is `full`, `api`, or `sign`. Everything after it -- the broker
connection, the database, the subscriptions -- is `INFO`, and so hidden by the
default `WARN` level until you set `logging.level: info`.

To run the packaged `ssoosshd.service` in a split mode, give it a drop-in such
as `/etc/systemd/system/ssoosshd.service.d/mode.conf`, then
`systemctl daemon-reload`. The empty `ExecStart=` line is required: it clears
the packaged unit's own command, and without it systemd refuses to load the
unit because a service of this type may have only one `ExecStart=`.

```ini
# systemd drop-in for an API instance
[Service]
ExecStart=
ExecStart=/usr/sbin/ssoosshd -c /etc/ssoossh/ssoosshd.yaml serve api
```

```ini
# systemd drop-in for a signer
[Service]
ExecStart=
ExecStart=/usr/sbin/ssoosshd -c /etc/ssoossh/ssoosshd.yaml sign
```

A drop-in changes the one packaged unit, so it gives one mode per host. To run
both on one host, see
[An API instance and a signer on one host](#an-api-instance-and-a-signer-on-one-host).

## Splitting the signer is worth it on one instance too

You do not need multiple instances to split the signer. One
`ssoosshd serve api` plus one `ssoosshd sign`, both connected to NATS, keeps
the CA key out of the web tier's memory, and the signer can live on a separate
machine.

```mermaid
flowchart LR
    accTitle: Why splitting the signer is worth it on a single instance
    accDescr {
      Browsers and clients reach ssoosshd serve api, which owns the database.
      Signing goes out over NATS: serve api publishes on certrequest.sign, the
      separate ssoosshd sign process consumes it, signs with the CA key held
      in ssh_key or ssh_key_file, in an ssh-agent or on a PKCS#11 token, and publishes on certrequest.signed
      for serve api to consume. The signer also announces its CA key on
      ca.key.announce. The CA key is only ever in the sign process, never in
      the one facing the network.
    }
    B["Browser and clients"] --> A["ssoosshd serve api"]
    A --> DB[("Database")]
    A -- "certrequest.sign" --> N["NATS"]
    N -- "certrequest.signed" --> A
    N -- "certrequest.sign" --> S["ssoosshd sign"]
    S -- "certrequest.signed" --> N
    S --> K["CA key: ssh_key, ssh_key_file,<br/>ssh-agent or PKCS#11"]
    S -- "ca.key.announce" --> N
    N -- "ca.key.announce" --> A
```

The web tier learns the CA public key from the signer's announcement rather
than from a key it holds: signers publish their public keys to a registry, and
`GET /api/ca` serves whatever the registry holds. Several signers may announce
at once, and several distinct keys may be active, which is what makes key
rotation and independent signers with different keys work -- clients and
`pam_ssoossh` accept a certificate signed by any of them.

## An API instance and a signer on one host

Run them as two units of your own, each with its own config file, and leave
the packaged `ssoosshd.service` disabled:

```bash
cp /usr/lib/systemd/system/ssoosshd.service /etc/systemd/system/ssoosshd-api.service
cp /usr/lib/systemd/system/ssoosshd.service /etc/systemd/system/ssoosshd-sign.service
```

In each copy, replace the `ExecStart=` line:

```ini
# /etc/systemd/system/ssoosshd-api.service
ExecStart=/usr/sbin/ssoosshd -c /etc/ssoossh/api.yaml serve api
```

```ini
# /etc/systemd/system/ssoosshd-sign.service
ExecStart=/usr/sbin/ssoosshd -c /etc/ssoossh/signer.yaml sign
```

```bash
systemctl daemon-reload
systemctl disable --now ssoosshd.service
systemctl enable --now ssoosshd-sign.service ssoosshd-api.service
```

Keep `ssh_key` and `hsm` out of `api.yaml`; only `signer.yaml` names the CA
key. If the key is in an ssh-agent, the
[ssh-agent drop-in](/ssoossh/operations/ssh-agent/) belongs to the signer's
unit, as `/etc/systemd/system/ssoosshd-sign.service.d/ssh-agent.conf`.

[`health.listen`](/ssoossh/reference/config/health/#listen) is off unless you
set it. If you turn it on in both files, give each its own address, such as
`127.0.0.1:8081` for the API instance and `127.0.0.1:8082` for the signer:
the two units share the host's network, and the second to start fails on an
address the first already holds. See
[Health checks](/ssoossh/operations/health-checks/).

What the package does with units of your own:

- **On upgrade** it restarts nothing, not even the packaged unit: it reloads
  systemd and stops there. Each process keeps running the old binary until you
  restart it, so restart both units after an upgrade.
- **On removal** it stops and disables only `ssoosshd.service`. Stop and
  disable your two units yourself, before their binary goes away.
- Your copies do not follow later changes to the packaged unit file. Compare
  them with `/usr/lib/systemd/system/ssoosshd.service` after an upgrade.

## Both split modes refuse the in-process broker

`gochannel` is in-process. A signing job published to it inside an API
instance would go nowhere, and a signer subscribing to it would never hear
anything. Rather than start and silently do nothing, both modes fail at
startup:

```text
api mode publishes signing jobs to the pub/sub broker; gochannel is
in-process only — set pubsub.backend to 'nats' or use full mode with an
in-process signer
```

```text
sign mode receives signing jobs from the pub/sub broker; gochannel is
in-process only — set pubsub.backend to 'nats' to run the signer as a
separate process, or use full mode with an in-process signer
```

The fix is the same either way: set
[`pubsub.backend`](/ssoossh/reference/config/pubsub/#backend) to `nats` and
give it a URL and mTLS credentials, or go back to `ssoosshd serve`.

Two neighbouring startup failures look similar and are not the same thing:

- `pubsub.backend: nats` with any of
  [`nats.cert_file`](/ssoossh/reference/config/pubsub/#natscert_file),
  [`nats.key_file`](/ssoossh/reference/config/pubsub/#natskey_file), or
  [`nats.ca_file`](/ssoossh/reference/config/pubsub/#natsca_file) unset or
  unreadable.
- [`multi_instance: true`](/ssoossh/reference/config/top-level/#multi_instance)
  with no explicit
  [`http.cookie_key`](/ssoossh/reference/config/http/#cookie_key).

Both are covered in
[Multi-instance and NATS](/ssoossh/operations/multi-instance/).

## Choosing

| You want | Run |
| --- | --- |
| the simplest thing that works | `ssoosshd serve` |
| the CA key out of the web tier | `ssoosshd serve api` + `ssoosshd sign` |
| the CA key in an HSM on a specific machine | `ssoosshd sign` on that machine, API elsewhere |
| more than one web instance behind a load balancer | several `serve api` + one or more `sign` |

Multi-instance needs more than the mode change -- PostgreSQL, a shared cookie
key, and NATS authorization. That is
[the next page](/ssoossh/operations/multi-instance/).
