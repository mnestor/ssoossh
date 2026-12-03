# User-docs screenshots

`make screens` (or `scripts/screens/run.sh`) retakes every screenshot in
`user-docs/`. It builds ssoosshd and the client from this tree, starts them
against a fake identity provider, an OpenLDAP container and a mail sink,
seeds the data the pictures show, captures each page with headless Chrome,
and stops everything again.

Needs Docker, Chrome, `sqlite3`, `python3`, and the loopback ports 8081,
8090, 9000, 2525 and 3389 free. Most of a run is the frontend build, when
the UI changed, and the seed's wait for two NSS syncs.

```sh
make screens                                     # everything
ONLY=dashboard,history scripts/screens/run.sh    # some shots
SCREENS_WORK=/path scripts/screens/run.sh        # reuse a seeded work dir (printed at the end)
KEEP=1 scripts/screens/run.sh                    # leave the stack up to look around
```

Review the images before committing them: `git diff --stat user-docs/` and
open the changed ones. Then update any alt text or caption the picture no
longer matches.

## Pieces

| Path | What it is |
| --- | --- |
| `run.sh` | Builds, starts, seeds, captures, stops. The only entry point. |
| `cmd/idp` | OIDC provider: a button per person in `people.json`, discovery, token, userinfo, JWKS. |
| `cmd/proxy` | Sits in front of ssoosshd on :8090 and stamps `X-Forwarded-For`, so one machine plays both the browser and the client. It also scrubs what the client reports about this machine. |
| `cmd/smtpsink` | Accepts mail on :2525 and writes each message to the work dir's `mail/`. |
| `cmd/shots` | Captures `shots.json` and redacts each page first. A page that still shows a local value is not written, and the run fails. |
| `internal/local` | This machine's identifying values and their public stand-ins, shared by the proxy and the capture. |
| `seed.sh` | Shell helpers: `setaddr`, `login`, `api`, `cli`. |
| `seed-data.sh` | Creates every record the pictures show, and records the ids `shots.json` opens. |
| `ldap/` | The OpenLDAP image: people, service accounts, groups, a disabled account, a uid collision. |
| `ssoosshd.yaml.in`, `ssoossh.yaml` | Server and client config. `run.sh` fills in the work dir. |

The Go tools are behind the `screens` build tag, so `go build ./...`,
`make test` and releases never include them. `make screens-check` vets and
tests them, and CI runs it.

## Adding a shot

Add an entry to `shots.json`:

```json
{"name": "admin-foo", "url": "/admin/foo/@SOMEID@", "wait": "main h1", "full": true, "settle": 500}
```

- `name` is the file written to `user-docs/src/assets/screens/` (or
  `public/screens/` with `"public": true`, for images Astro must not process).
- `user` signs in someone other than `mnestor` (see `people.json`).
- `@SOMEID@` is filled from `ids.env`, which `seed-data.sh` writes. Add the
  id there. A placeholder with no value fails the run, rather than
  capturing a not-found page.
- `js` runs before the capture, as the body of an async function: open a
  menu, press a button. `height`, `full` and `clip` size the image.

## Keeping local values out

Two layers, both driven by `internal/local`:

1. The proxy rewrites the client's own report before ssoosshd stores it,
   by field name: username, hostname, machine id, remote host, and the work
   dir's paths in the command line.
2. `cmd/shots` rewrites every page (`redact.js`), then reads the page text
   back and refuses to write the image if the hostname, machine id, work
   dir, `localhost` or `127.0.0.1` is still visible.

When a capture fails with "page still shows ...", add a rule to
`local.PageMap` rather than working around it in one shot.

## Why it is built this way

- **The IdP is `localhost`, never `127.0.0.1`.** ssoosshd is reached at
  `localhost:8090`. An IdP on 127.0.0.1 is a different site to the browser,
  which then withholds ssoosshd's strict state cookie on the way back
  ("state missing or mismatched").
- **The proxy uses `Rewrite`, not `Director`.** `Director` appends the
  proxy's peer to `X-Forwarded-For`, and the Diagnostics page would show it.
- **The ports are fixed.** The redaction rules name them.
- **The pending uid change waits for a sync.** ssoosshd only holds a change
  for a row it has already stored, so the seed waits for tbrown to be
  stored before moving his uid.
