# Security Policy

## Reporting a vulnerability

Please report security issues **privately** — open a regular issue only for
non-sensitive hardening suggestions.

- Preferred: open a [private security advisory](../../security/advisories/new)
  on the repository (if the hosting platform supports it), or
- Email the maintainer address listed on the repository profile with subject
  `[SECURITY] Mynah`.

You should get an acknowledgement within 72 hours. Please include a minimal
reproduction and the deployment shape (compose / bare-process, which engines).

## Deployment model & what to know before exposing anything

cored has **two HTTP surfaces** with different trust levels.

| Surface | Standalone HTTP default | Auth | Notes |
|---|---|---|---|
| Visitor (`/offer`, `/human`, `/interrupt_talk`, `/channel/*`) | `:8020` | optional session tokens for controls, separate channel admission rules | worker-backed offers consume GPU capacity |
| Admin (`/api/v1/*`, console) | `127.0.0.1:9080` with `--db` | Bearer JWT | keep admin HTTP on loopback |

### TLS

Standalone `cored` serves HTTP only by default. Set `--tls-listen=:8443` to
add visitor HTTPS on port 8443. Admin HTTPS has a separate
`--admin-tls-listen` setting. HTTP stays active, so keep its ports private.
Both HTTPS listeners use `--tls-cert` and `--tls-key` (by default
`cored.crt` and `cored.key` in the working directory). If either file is
missing, cored tries to write a new self-signed pair.

Both Compose stacks enable visitor HTTPS and mount the repository's `tls/`
directory read-only. **Prepare the certificate and key on the host before
startup.**

| Stack | Visitor HTTP | Visitor HTTPS | Default certificate setup |
|---|---|---|---|
| Dev | `:8050` | `:8455` | Run [`bash deploy/compose/init-dev-tls.sh`](deploy/compose/README.md#configure-and-initialize-dev-tls) from the repository root for a self-signed `tls/cored.crt` and `tls/cored.key` pair. |
| Full | `:8020` | `:8443` | Install a [trusted certificate](docs/guide/deploy.md#tls) at `tls/server.fullchain.crt` and its key at `tls/server.key`. |

Browser microphone access requires a secure origin. Use self-signed
certificates only for local testing. Full Compose also serves admin HTTPS
on `:9443` by default with the same certificate as the visitor API. Restrict
that port to your admin network.

### Hardening notes

- **Pin cloud bootstrap downloads.** Bootstrap runs as root. Set the
  [optional SHA-256 pins](deploy/cloud/README.md#optional-sha-256-verification)
  `MYNAH_CORED_SHA256`, `MYNAH_PRESETS_SHA256`, `MYNAH_MINICONDA_SHA256`
  and `MYNAH_OLLAMA_SHA256` from a trusted source independent of the mirror.
  Mynah does not publish a signed checksum manifest. A pin checks file
  integrity but does not authenticate the publisher.
  - Malformed pins stop bootstrap before downloads. A mismatch stops it
    before the affected file is installed, extracted or run. Pinning cored
    also covers cached and local binaries and disables the Go build fallback.
  - The FlashHead source clone, model downloads, pip/conda dependencies and
    already extracted presets, Miniconda and Ollama remain outside these checks.
- **Give each cloud instance its own PostgreSQL password.** The default
  `mynahctl prepare-image` saves an empty cluster and its password in the
  image. All clones inherit that password, even though each gets its own
  admin password, JWT secret and TLS certificate. On a disposable builder,
  use `mynahctl prepare-image --defer-db-init` to generate the database
  credentials on each clone's first start. Follow the
  [capture checks](deploy/cloud/README.md#preparing-an-image-for-capture)
  because older controllers silently ignore the flag. Both modes destroy
  existing data. Upgrading does not rotate credentials on deployed instances.
- **Enable `--require-session-token` on cored** after updating your clients.
  It defaults to off for compatibility. Session IDs are sequential and easy to
  guess. With the flag off, anyone who can reach the visitor API and knows a
  live ID can control that session, including a console playground session.
  With the flag on, each successful `/offer` or `/channel/offer` returns a fresh
  `session_token` alongside `sessionid`, including for audio-only channels.
  Send both fields in the JSON body of `/human`, `/interrupt_talk`,
  `/is_speaking`, `/action` and `/set_audiotype`. Missing, invalid and expired
  credentials return HTTP 401. Playground sessions have no visitor token.
  Channel admission rules still govern `/channel/offer`. The channel `token`
  cannot authorize controls, and raw `/offer` remains open.
- **Protect the session token as a bearer credential.** Use HTTPS, keep it
  in memory only and discard it on disconnect or failed negotiation. Keep
  tokens out of URLs, browser storage, events and logs, including proxy
  request and response body logs. cored keeps only a SHA-256 digest for the
  lifetime of the session. Reconnect with a new offer to get a new token.
- **Keep worker ports private.** Compose uses host networking. The inference
  gRPC workers (`[::]`) and EdgeTTS HTTP (`0.0.0.0`) listen on all interfaces
  by default and do not authenticate callers. On a single host, set
  `MYNAH_WORKER_BIND=127.0.0.1` to limit access to loopback. For a split
  deployment, choose a private IP that cored can reach and restrict access
  with a firewall. Leaving the variable unset or empty preserves the defaults.
  Mandatory loopback binding and mutual TLS (mTLS) remain open decisions.
- **Limit MuseTalk to trusted bakes.** Set
  `MYNAH_MUSETALK_BAKE_ROOT=/absolute/trusted/bakes` on cored, MuseTalk workers
  and standalone bake jobs. Use an existing, dedicated directory, usually
  `AVATAR_BAKES_DIR`. The catalog may also sit below it. Every avatar,
  including the startup avatar, must be a subdirectory. An unset or empty
  value preserves the existing unrestricted path behavior.
  - Full Compose mounts the root at the same absolute path, read-only for
    serving workers and writable for cored and one-shot bake jobs. Use a
    canonical path distinct from other mount points. When changing the
    setting, recreate cored and existing workers, including dynamic pool
    workers. Cored passes the setting to new MuseTalk workers and one-shot
    bake jobs. Keep uploads and scratch in the separate `AVATAR_BAKE_WORK_DIR`.
  - Workers check resolved directories and artifacts before loading a bake
    at startup, on demand or through preload. Output, staging, replacement
    and cleanup checks reject the root itself and paths that escape it.
    Use real directories for output entries. The runner also rejects
    absolute symlinks beneath the root, even if they point back inside.
  - Restrict write access to trusted publishers. Path checks cannot prevent
    a concurrent writer from swapping files or make a malicious pickle safe.
    Only load bakes from trusted sources. The maintainers still need to decide
    whether to require containment by default and how to migrate legacy assets.
- **Initial admin password is printed to the process log** on first start and
  the console requires a change on first login. Treat early logs as sensitive
  and rotate the password immediately. By default, changing the password leaves
  existing logins valid. See [Admin token revocation](#admin-token-revocation).
- **Visitor endpoints are rate-limited per IP**. Offers and controls share
  `--visitor-rate-limit` (default 30 req/min). Polling `/is_speaking` has a
  separate limit of 300 req/min. Set `--visitor-rate-limit=0` to disable both.
  To limit GPU load, the avatar worker serves one session at a time and published
  channels enforce `max_concurrent`. For a public internet deployment, put
  cored behind your own gateway/WAF and use **published channels** (token /
  allowed-domain / CIDR) rather than exposing the raw `/offer` route.
- **Uploads** for training, motion extraction and voice cloning require a
  nonempty [`consent` field](docs/compliance.md). Training and motion handlers
  stream video to temporary files. Voice cloning reads up to five reference
  clips (20 MiB each) into memory and re-encodes the multipart request in a
  `bytes.Buffer` before sending it to the TTS service.

## Admin token revocation

cored generates the JWT signing secret on first start and stores it in
`settings`. Admin JWTs expire after 24 hours. To revoke them on password
change, start cored with `--revoke-admin-tokens-on-password-change` (default
`false`). Use the same setting on every replica serving the admin API.
Changing it requires a restart.

**Enabling revocation forces anyone with a token that lacks `ver` to sign in
again. Disabling it during rollback can make revoked tokens valid again until
their original expiry.**

| Admin token or event | Off (default) | On |
|---|---|---|
| Pre-upgrade JWT without `ver` | Valid until expiry | Rejected immediately |
| JWT issued while off | Valid until expiry | Rejected immediately |
| `ver` matches the account's current version | Valid until expiry | Valid until expiry |
| Stale `ver` | Valid until expiry | Rejected |
| Password change succeeds | Existing logins stay valid | All earlier tokens for that account are revoked, including the caller's |
| Password change fails | No revocation | No revocation |
| cored restarts | Tokens keep their original expiry | Revocations persist in PostgreSQL |
| Verification database unavailable | No database lookup | Access denied (HTTP 503) |

Migration `0012` adds `admins.token_epoch`, initially zero. Every successful
password change increments this counter atomically with the password update,
even while revocation is off. This keeps older versions invalid when you
re-enable the check.

With the flag off, cored omits `ver` from new tokens. With it on, cored
stores the counter as a decimal string in the `ver` claim. Checking the
version adds one PostgreSQL read per authenticated request. A missing
account or a missing, malformed or stale version returns HTTP 401.

Revocation takes effect at the next authorization check after the password
change commits. Requests already admitted and active streams continue.

## Supported versions

Security fixes land on `main`. Pin a tagged release and track the changelog.
