#!/usr/bin/env bash
# Run with bash deploy/cloud/test-mynahctl-db.sh. No root, PostgreSQL, GPU or network.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/deploy/cloud" "$tmp/conda"/{etc/profile.d,envs/mynah/bin}
touch "$tmp/conda/etc/profile.d/conda.sh"
ctl="$tmp/deploy/cloud/mynahctl"

# Only run a private copy. Redirect root history, replace network/process hooks
# before dispatch, and give the child an allowlisted PATH with a guarded rm.
sed 's@/root/\.bash_history@"$HOME/.bash_history"@; /^case "${1:-}" in/i . "$SRC/hooks"
' "$here/mynahctl" > "$ctl"
grep -Fxq ". \"\$SRC/hooks\"" "$ctl"
if grep -Eq '/root/|[[:space:]]/tmp/' "$ctl"; then echo "unisolated path in controller" >&2; exit 1; fi
for name in bash cat chmod cmp dirname flock grep mkdir mktemp mv openssl sed seq sleep stat tail touch; do
  ln -s "$(command -v "$name")" "$tmp/bin/$name"
done
ln -s "$(command -v python3)" "$tmp/conda/envs/mynah/bin/python"
cat > "$tmp/bin/rm" <<'SH'
#!/bin/bash
for path; do
  [[ $path == -* || ( $path == "$HOME/"* && $path != */../* ) ]] || exit 1
  if [[ $FAIL == cleanup && $path == "$HOME/tls" ]]; then exit 1; fi
done
exec /bin/rm "$@"
SH
cat > "$tmp/bin/chown" <<'SH'
#!/bin/bash
echo "$*" >> "$HOME/owners"
SH
cat > "$tmp/bin/su" <<'SH'
#!/bin/bash
[[ $1 == -s && $2 == /bin/bash && $3 == mynah && $4 == -c ]] || exit 1
exec bash -c "$5"
SH
chmod +x "$tmp/bin/"{rm,chown,su}

cat > "$tmp/env" <<'SH'
PREFIX=$HOME
PG_PREFIX=$SRC/pg
PG_DATA=$PREFIX/pgdata
CONDA_ROOT=$SRC/conda
FH_DIR=$PREFIX/flash
PG_PORT=5432 HTTP_PORT=8020 TLS_PORT=8443 ADMIN_PORT=9443 ADMIN_HTTP_PORT=9080 ICE_TCP_PORT=8444
AVATAR_PORT=9421 TURN_PORT=9406 TTS_PORT=8091 ASR_PORT=9402 VOICE=test
SH

cat > "$tmp/hooks" <<'SH'
SERVICES=pg
if [[ $FULL == yes ]]; then SERVICES="pg cored"; fi
sleep(){ :; }
du(){ :; }
df(){ :; }
kill(){ echo kill >> "$PREFIX/events"; }
port_open(){ [[ $1 != "$PG_PORT" || -f $PREFIX/running || -f $PREFIX/listener ]]; }
openssl(){
  if [[ $1 == rand && $FAIL == rand ]]; then return 1; fi
  command openssl "$@"
}
spawn(){
  [[ $1 == cored && -f $PG_DATA/db && $* == *"--db=$(dsn)"* ]] || return 1
  if [[ ! -f $PG_DATA/admin ]]; then
    echo "initial admin — password=stub" >> "$LOGS/cored.log"
    touch "$PG_DATA/admin"
  fi
}
curl(){
  case "$*" in
    *auth/login*stub*) echo '{"data":{"token":"stub"}}';;
    *config/avatar*'Bearer stub'*luna*) echo luna >> "$PREFIX/events";;
    *) return 1;;
  esac
}
SH

mkdir -p "$tmp/pg/bin"
cat > "$tmp/pg/stub" <<'SH'
#!/bin/bash
set -eu
name=${0##*/}
echo "$name" >> "$PREFIX/events"
case "$name" in
  initdb)
    [[ $* == *"-D $PG_DATA -U mynah"* && $* == *"--auth=scram-sha-256"* ]]
    for arg; do if [[ $arg == --pwfile=* ]]; then file=${arg#*=}; fi; done
    [[ $file == "$PREFIX"/.mynah-pgpw.* && $(stat -c %a "$file") == 600 ]]
    [[ $(stat -c %a "$PG_DATA") == 700 && $(stat -c %a "$PREFIX/.pgpass") == 600 ]]
    grep -Fxq "mynah $file" "$PREFIX/owners"
    grep -Fxq "mynah:mynah $PG_DATA" "$PREFIX/owners"
    cmp -s "$file" "$PREFIX/.pgpass"
    echo 16 > "$PG_DATA/PG_VERSION"
    if [[ $FAIL == slow ]]; then sleep 0.2; fi
    [[ $FAIL != initdb ]];;
  pg_ctl)
    case " $* " in
      *" status "*) [[ $FAIL != status ]] || exit 4; [[ -f $PREFIX/running ]] || exit 3;;
      *" stop "*) [[ $FAIL != stop ]]; rm -f "$PREFIX/running";;
      *" start "*) [[ -s $PG_DATA/PG_VERSION && $FAIL != start && ! -e /proc/$$/fd/9 ]]; touch "$PREFIX/running";;
      *) exit 1;;
    esac;;
  psql|createdb)
    [[ -f $PREFIX/running && $PGPASSWORD == "$(cat "$PREFIX/.pgpass")" && $FAIL != "$name" ]]
    if [[ $name == createdb ]]; then
      [[ ${!#} == mynah && ! -e $PG_DATA/db ]]
      touch "$PG_DATA/db"
    elif [[ $* == *data_directory* ]]; then
      dir=$PG_DATA
      if [[ $FAIL == foreign ]]; then dir=other; fi
      if [[ -f $PG_DATA/db ]]; then echo "$dir|t"; else echo "$dir|f"; fi
    elif [[ -f $PG_DATA/db ]]; then echo 1; fi;;
esac
SH
chmod +x "$tmp/pg/stub"
for name in initdb pg_ctl createdb psql; do ln -s ../stub "$tmp/pg/bin/$name"; done

# Exercise just bootstrap's DB and TLS decisions, without provisioning a host.
cat > "$tmp/bootstrap" <<'SH'
set -euo pipefail
set -a; . "$MYNAH_ENV"; set +a
mkdir -p "$PREFIX/tls"
log(){ echo "$*"; }
die(){ echo "$*" >&2; exit 1; }
SH
sed -n '/^\. .*deploy\/cloud\/mynahctl"/,/^) 9</p; /^if .*pg-init-pending.*cored.crt/,/^fi$/p' \
  "$here/bootstrap.sh" >> "$tmp/bootstrap"
grep -Fq pg_initdb "$tmp/bootstrap"
grep -Fq 'openssl req' "$tmp/bootstrap"

fail(){ echo "FAIL: ${p##*/}: $*" >&2; cat "$p/log" >&2; exit 1; }
run(){
  env -i PATH="$tmp/bin" MYNAH_ENV="$tmp/env" SRC="$tmp" HOME="$p" TMPDIR="$p" \
    FAIL="${FAIL:-}" FULL="${FULL:-}" bash "$@" >> "$p/log" 2>&1
}
ok(){ run "$ctl" "$@" || fail "$* failed"; }
reject(){ if run "$ctl" "$@"; then fail "$* succeeded"; fi; }
clean(){
  if compgen -G "$p/.mynah-pgpw.*" || compgen -G "$p/.pgpass.*"; then fail "password file leaked"; fi
}
fresh(){
  [[ -f $p/.pg-init-pending && ! -s $p/.pg-init-pending && ! -e $p/.pgpass && ! -e $p/pgdata ]] ||
    fail "expected a deferred image"
  clean
}
clone(){ p="$tmp/$1"; cp -a "$tmp/image" "$p"; }
once(){ [[ $(grep -cx "$1" "$p/events") == 1 ]] || fail "expected $1 exactly once"; }

p="$tmp/builder"
mkdir -p "$p"/{tls,data/tmp,run,logs}
run "$tmp/bootstrap" || fail "fresh bootstrap"
[[ -s $p/tls/cored.crt && -s $p/pgdata/PG_VERSION ]] || fail "missing bootstrap output"
touch "$p"/{env,.firstboot-done,.bash_history,logs/old,data/tmp/old,running}
echo stub > "$p/run/cored.pid"
cp "$p/.pgpass" "$p/original"
: > "$p/events"
reject prepare-image --unknown
reject prepare-image --defer-db-init --unknown
reject prepare-image --defer-db-init --defer-db-init
[[ ! -s $p/events && -f $p/run/cored.pid && -f $p/pgdata/PG_VERSION ]] || fail "destructive argument handling"
for error in stop status; do
  FAIL=$error reject prepare-image --defer-db-init
  cmp -s "$p/.pgpass" "$p/original" || fail "$error scrubbed password"
  [[ -f $p/pgdata/PG_VERSION && ! -e $p/.pg-init-pending ]] || fail "$error scrubbed data"
done
touch "$p/listener"
reject prepare-image --defer-db-init
[[ -f $p/pgdata/PG_VERSION && ! -f $p/running ]] || fail "scrubbed despite remaining listener"
rm "$p/listener"
ok prepare-image --defer-db-init
fresh
for path in tls .firstboot-done .bash_history logs/old data/tmp/old run/cored.pid pg.log; do
  [[ ! -e $p/$path ]] || fail "did not scrub $path"
done
rm "$p/original"
run "$tmp/bootstrap" || fail "pending bootstrap"
fresh
[[ ! -e $p/tls/cored.crt ]] || fail "bootstrap minted TLS on pending image"
: > "$p/events"
cp -a "$p" "$tmp/image"

ok prepare-image
[[ -s $p/pgdata/PG_VERSION && -s $p/.pgpass && ! -e $p/.pg-init-pending ]] || fail "legacy preparation"
cp "$p/.pgpass" "$p/original"
run "$tmp/bootstrap" || fail "repeat bootstrap"
ok start
[[ -f $p/pgdata/db ]] || fail "legacy startup"
cmp -s "$p/original" "$p/.pgpass" || fail "legacy password changed"
once initdb
clean

FAIL=cleanup reject prepare-image --defer-db-init
[[ ! -e $p/.pg-init-pending ]] || fail "published marker before cleanup finished"

for instance in a b; do
  clone "$instance"
  FULL=yes ok start
  [[ ! -e $p/.pg-init-pending && -f $p/pgdata/admin && -s $p/tls/cored.key && -s $p/tls/cored.crt &&
     -f $p/.firstboot-done ]] || fail "incomplete first start"
  cp "$p/.pgpass" "$p/original"
  FULL=yes ok restart
  cmp -s "$p/.pgpass" "$p/original" || fail "password changed"
  once luna; once initdb; once createdb; clean
done
if cmp -s "$tmp/a/.pgpass" "$tmp/b/.pgpass"; then fail "clones shared a password"; fi

clone concurrent
FAIL=slow ok start & first=$!
FAIL=slow ok start & second=$!
wait "$first" || fail "first concurrent start"
wait "$second" || fail "second concurrent start"
once initdb; once createdb; clean

clone failures
touch "$p/listener"
reject start
fresh
rm "$p/listener"
FAIL=rand reject start
fresh
FAIL=initdb reject start
clean
cp "$p/.pgpass" "$p/original"
reject start
once initdb
cmp -s "$p/original" "$p/.pgpass" || fail "lost password after initdb failure"
[[ -f $p/.pg-init-pending && -s $p/pgdata/PG_VERSION ]] || fail "lost interrupted cluster"

clone retry
for error in start psql foreign createdb; do
  FAIL=$error reject start
  [[ $(cat "$p/.pg-init-pending") == initialized && ! -e $p/pgdata/db ]] || fail "$error lost initialized stage"
  if [[ $error == start ]]; then cp "$p/.pgpass" "$p/original"; fi
  clean
done
once createdb
run "$tmp/bootstrap" || fail "partial bootstrap"
ok start
once initdb
cmp -s "$p/.pgpass" "$p/original" || fail "retry replaced credentials"
[[ -f $p/pgdata/db && ! -e $p/.pg-init-pending ]] || fail "retry did not finish"
echo initialized > "$p/.pg-init-pending"
ok start
[[ ! -e $p/.pg-init-pending ]] || fail "retry with existing database"
echo initialized > "$p/.pg-init-pending"
rm "$p/.pgpass"
reject start
[[ ! -e $p/.pgpass && -f $p/pgdata/db ]] || fail "replaced missing password"
mv "$p/original" "$p/.pgpass"
rm "$p/pgdata/PG_VERSION"
reject start
once initdb

clone inconsistent
echo unexpected > "$p/.pg-init-pending"
reject start
: > "$p/.pg-init-pending"
touch "$p/.pgpass"
reject start
[[ ! -s $p/.pgpass && ! -e $p/pgdata ]] || fail "overwrote unexpected password"
rm "$p/.pgpass"
mkdir "$p/pgdata"
touch "$p/pgdata/.keep"
reject start
[[ -f $p/pgdata/.keep ]] || fail "erased unexpected data"
rm "$p/.pg-init-pending"
touch "$p/listener"
reject start
if run "$tmp/bootstrap"; then fail "reinitialized damaged installation"; fi
[[ ! -e $p/.pgpass && -f $p/pgdata/.keep && ! -s $p/events ]] || fail "mutated damaged installation"
echo "Cloud PostgreSQL lifecycle tests passed"
