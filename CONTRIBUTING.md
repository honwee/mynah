# Contributing to Mynah

Thanks for your interest! This page gets you from clone to a working dev loop.

## Dev environment

For the default [dev Compose stack](deploy/compose/README.md), use Linux,
OpenSSL 1.1.1+, Docker Compose v2 and an NVIDIA GPU with CDI. Set
`FLASHHEAD_GPU` and a writable absolute `FLASHHEAD_DIR` in `.env`.

```bash
cd deploy/compose
test -f .env || cp .env.example .env
"${EDITOR:-vi}" .env
bash init-dev-tls.sh
bash setup-flashhead.sh --compose
docker compose up -d --build cored flashhead
```

No GPU? You can still build and test the Go core (`go build ./... && go test
./...`) and run the training worker in simulate mode
(`PL_TRAIN_MODE=simulate python workers/avatartrain/server.py`).

Go 1.26+; Python workers target 3.10+. Regenerate gRPC stubs with `buf
generate` (config in `buf.gen.yaml`) — generated code lives in `gen/` and is
committed.

## Local verification

From the repository root, run `bash scripts/test-all.sh`. It runs
`go test -race -count=1 ./...` with the installed Go toolchain and cached
modules, then the browser JavaScript, deployment shell and Python suites
and static checks for both Compose files. It installs nothing and starts
no containers.

Each suite reports `PASS`, `FAIL` or `SKIP`. Missing optional tools skip
only the affected suites. These include Node with `node --test`, Python 3,
NumPy for avatar sessions, PyYAML for Compose, OpenSSL, `sha256sum`, GNU
`stat` and `flock`. The runner finishes the remaining suites before exiting
nonzero for a failure or a missing Go toolchain.

To include the PostgreSQL tests, set `MYNAH_TEST_DATABASE_URL` to a dedicated
test database where the test role can create schemas. The runner skips these
tests when the variable is unset. An unusable value fails the run. Go output
is suppressed when a test DSN is supplied to keep credentials out of logs.

Run `python3 deploy/compose/test-config.py --self-test` to exercise the
checker with invalid fixtures. Static checks do not start or smoke-test Compose.

## Before you open a PR

- `go build ./... && go vet ./... && go test ./...` must pass (CI enforces).
- Python: `python -m compileall workers deploy/setup` must pass.
- Match the surrounding style — this codebase leans on package-level doc
  comments that explain *why*; keep them accurate when you change behavior.
- One logical change per PR. Include what you tested (the e2e path you drove,
  not just unit tests) in the description.

## Architecture orientation

Read the README's Architecture section first. The short version: `cored` (Go)
owns WebRTC + session pacing and talks to Python workers over gRPC contracts
in `proto/`. Feature extensions (training, voice clone, motion, bake, rerank)
mount through the `core.AdminExtension` seam — adding a new admin feature
usually means a new package under `internal/` plus a registration line in
`cmd/cored/main.go`, never edits to the control plane.

## Reporting issues

Use the issue templates. For anything security-sensitive, see
[SECURITY.md](SECURITY.md) — do not open a public issue.
