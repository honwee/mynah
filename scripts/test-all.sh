#!/usr/bin/env bash
# Local checks only. Keep going after a failure so every suite gets a result.
set +x
set -uo pipefail
unset CDPATH
script=${BASH_SOURCE[0]}
[[ $script == */* ]] || script=./$script
cd -- "${script%/*}/.." || exit 1
failed=0

fail_suite() {
  printf 'FAIL %s (%s)\n' "$1" "$2"
  failed=1
}

run_suite() {
  local name=$1
  shift
  if "$@"; then
    printf 'PASS %s (exit 0)\n' "$name"
  else
    fail_suite "$name" "exit $?"
  fi
}

optional_suite() {
  local name=$1 tools=$2 tool
  shift 2
  for tool in $tools; do
    case $tool in
      GNU-stat)
        stat -c %a . >/dev/null 2>&1 && continue
        tool='GNU stat'
        ;;
      NumPy) python3 -c 'import numpy' >/dev/null 2>&1 && continue ;;
      PyYAML) python3 -c 'import yaml' >/dev/null 2>&1 && continue ;;
      *) command -v "$tool" >/dev/null && continue ;;
    esac
    printf 'SKIP %s (requires %s)\n' "$name" "$tool"
    return
  done
  run_suite "$name" "$@"
}

go_race() (
  # Use the installed toolchain and module cache. Never provision dependencies.
  export GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none
  # Don't let pgx fill gaps in a test DSN from ambient database credentials.
  unset PGHOST PGHOSTADDR PGPORT PGDATABASE PGUSER PGPASSWORD PGSERVICE PGSERVICEFILE
  export PGPASSFILE=/dev/null
  if [[ -n ${MYNAH_TEST_DATABASE_URL:-} ]]; then
    # pgx errors can echo a malformed DSN, including parts of a password.
    exec >/dev/null 2>&1
  fi
  go test -race -count=1 ./...
)

unset PL_DB_DSN DATABASE_URL POSTGRES_PASSWORD
go_suite='Go race tests'
if [[ -z ${MYNAH_TEST_DATABASE_URL+x} ]]; then
  printf 'SKIP PostgreSQL tests (MYNAH_TEST_DATABASE_URL unset)\n'
elif [[ -z ${MYNAH_TEST_DATABASE_URL//[[:space:]]/} ]]; then
  fail_suite 'PostgreSQL tests' 'MYNAH_TEST_DATABASE_URL supplied but blank'
  unset MYNAH_TEST_DATABASE_URL
else
  go_suite+=' including PostgreSQL (output hidden to protect credentials)'
fi
if command -v go >/dev/null; then
  run_suite "$go_suite" go_race
else
  fail_suite "$go_suite" 'go missing, verification incomplete'
fi
unset MYNAH_TEST_DATABASE_URL

for dir in web/admin web/sdk web/vrm-demo; do
  optional_suite "$dir" node node --test "$dir"/*.test.mjs
done

shell_suite() {
  local shell=$1 path=$2
  shift 2
  optional_suite "$path" "$shell dirname mktemp $*" "$shell" "$path"
}
shell_suite sh deploy/cloud/test-bootstrap-verify.sh bash sha256sum GNU-stat
shell_suite bash deploy/cloud/test-mynahctl-db.sh python3 openssl GNU-stat flock
shell_suite bash deploy/compose/test-init-dev-tls.sh python3 openssl stat
shell_suite bash deploy/compose/test-setup-flashhead.sh
shell_suite bash deploy/setup/test-model-paths.sh

# test_helper imports the sibling helper module directly.
setup_tests() (
  cd deploy/setup && python3 -m unittest test_helper.py
)
optional_suite deploy/setup/test_helper.py python3 setup_tests
for test in workers/test_worker_bind.py workers/avatar/test_bake_paths.py; do
  optional_suite "$test" python3 python3 -m unittest "$test"
done
optional_suite workers/avatar/test_avatar_session.py 'python3 NumPy' \
  python3 -m unittest workers/avatar/test_avatar_session.py
optional_suite deploy/compose/test-config.py 'python3 PyYAML' python3 deploy/compose/test-config.py

exit "$failed"
