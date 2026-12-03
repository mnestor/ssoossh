---
title: Health checks
description: Liveness and readiness probes for every run mode, the local health listener, ssoosshd healthcheck for containers, and /readyz for load balancers.
sidebar:
  order: 13
---

ssoosshd answers two questions about itself:

- **Liveness** (`/healthz`): is the process answering at all? Restart it if not.
- **Readiness** (`/readyz`): can it do its job right now? Stop sending it work
  if not, and wait.

A process can be alive and not ready: an API instance that has lost its
database, or a signer whose NATS connection is reconnecting. Both keep
running and recover on their own, so a supervisor should restart on
liveness and a load balancer should route on readiness.

## What readiness checks

Each mode checks what it needs, and nothing it does not:

| Check | `serve` | `serve api` | `sign` |
| --- | --- | --- | --- |
| `database`: a ping through the server's own pool | yes | yes | |
| `nats`: both broker connections connected | on a NATS backend | yes | yes |
| `ca_key`: a signature with the CA key, verified | yes | | yes |

Each check is bounded by
[`health.check_timeout`](/ssoossh/reference/config/health/#check_timeout)
(3s), and one that has not answered by then fails even if it is still
running. A hung HSM or network token therefore fails the probe instead of
hanging it.

The `ca_key` check makes a real signature, through the same key source the
signer uses, so it finds a token that has been removed, an agent that has
lost its key, or an HSM session that has died. Its result is shared for 30
seconds, so however often you probe, the key signs at most twice a minute.
The signed bytes are a fixed prefix and a random nonce that cannot parse as a
key or certificate, and the signature is discarded.

## The health listener

Every mode, `sign` included, can open a second, plain-HTTP listener for
probes. It is off until you set
[`health.listen`](/ssoossh/reference/config/health/#listen):

```yaml
health:
  listen: "127.0.0.1:8081"   # off by default
  # listen: "unix:/run/ssoossh/health.sock"
```

Off by default, an upgrade never stops ssoosshd starting because something
else already holds the port. Once you set an address, one that cannot be
bound does stop the start, with an error naming `health.listen`.

It answers `/healthz` and `/readyz` with no TLS, no PROXY protocol header and
no Host check, so a local probe works whatever the main listener requires.
Its `/readyz` names each check and its error:

```bash
$ curl -s http://127.0.0.1:8081/readyz
{"ready":false,"checks":{"ca_key":"ok","nats":"NATS subscriber connection is RECONNECTING"}}
```

That detail is for the operator, and nothing on the listener asks who is
calling. Keep it on loopback or a socket; a start logs a warning for any other
address.

:::caution[Two processes on one host]
An API instance and a signer on the same host (two systemd units, or two
containers sharing the host network) cannot share an address. Give each its
own `health.listen`; the second process otherwise refuses to start with an
error naming `health.listen`. Containers with their own network
namespace each have their own loopback and need no change.
:::

## `ssoosshd healthcheck`

The images are distroless, with no shell or curl, so the binary probes
itself. [`ssoosshd healthcheck`](/ssoossh/reference/cli/ssoosshd/healthcheck/)
reads `health.listen` from the same configuration file the process runs
with, so set it there first, then asks `/readyz`, and exits 0 when the instance is ready and 1 when it is
not, naming each failing check:

```yaml
# docker-compose.yml
services:
  signer:
    image: ghcr.io/mnestor/ssoossh-server:${SSOOSSHD_VERSION}
    command: ["-c", "/etc/ssoossh/signer.yaml", "sign"]
    healthcheck:
      test: ["CMD", "/usr/local/sbin/ssoosshd", "-c", "/etc/ssoossh/signer.yaml", "healthcheck"]
      interval: 30s
      timeout: 15s
      start_period: 90s
      retries: 3
```

Pass the same `-c` as the process: without it the command searches the
default locations and may read a different file. `--address` skips the file
and probes the address given, and `--live` asks only `/healthz`.

The image declares no `HEALTHCHECK` of its own, because the configuration
path differs from one deployment to the next. Docker only marks a container
unhealthy; it does not restart it. Restarting on failure is the job of
whatever runs the container, and ssoosshd exits on its own when it cannot
recover (a NATS connection closed for good, for example).

## `/readyz` on the main listener

`serve` and `serve api` also answer `/readyz` on the main listener, next to
`/healthz`, so a load balancer can take out of rotation an instance that has
lost its database or broker. It runs the same checks but answers only

```json
{"status":"ready"}
```

with 200, or `{"status":"not ready"}` with 503, because anyone can reach that
listener. Like `/healthz`, it is registered ahead of the host-name check, so a
probe can address the instance by IP.

With [`http.proxy_protocol`](/ssoossh/reference/config/http/#proxy_protocol)
set, the main listener refuses a connection from a listed proxy that does not
start with a PROXY header, health checks included. In haproxy that is
`check-send-proxy` on the server line:

```text
backend ssoosshd
    option httpchk GET /readyz
    http-check expect status 200
    server api1 10.0.0.11:8443 ssl verify required ca-file /etc/haproxy/internal-ca.pem send-proxy-v2 check check-send-proxy
```

Probes count against [`http.rate_limit`](/ssoossh/reference/config/http/#rate_limit)
for the prober's address like any other request (loopback is exempt). A check
every few seconds is well inside the default of 60 a minute.
