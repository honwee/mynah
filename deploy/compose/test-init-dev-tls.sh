#!/usr/bin/env bash
# Run with bash deploy/compose/test-init-dev-tls.sh. Uses OpenSSL and Python 3.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT

# Exercise the actual checkout-relative default without touching the checkout.
mkdir -p "$tmp/deploy/compose"
cp "$here/init-dev-tls.sh" "$tmp/deploy/compose/"
cd "$tmp"
init="$PWD/deploy/compose/init-dev-tls.sh"
(cd deploy/compose && bash init-dev-tls.sh)
python3 - <<'PY'
import ssl
import stat
from pathlib import Path

key = Path("tls/cored.key")
assert stat.S_IMODE(key.stat().st_mode) == 0o600
ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER).load_cert_chain("tls/cored.crt", str(key))
PY
san="$(openssl x509 -in tls/cored.crt -noout -ext subjectAltName)"
[[ "$san" == *DNS:localhost* && "$san" == *"IP Address:127.0.0.1"* ]]
openssl verify -CAfile tls/cored.crt -purpose sslserver \
  -verify_hostname localhost -verify_ip 127.0.0.1 tls/cored.crt

# A second run must leave both the bytes and timestamps alone.
touch -t 202001010000 tls/cored.{crt,key}
cp -Rp tls original
bash "$init"
diff -rq original tls
[[ ! tls/cored.crt -nt original/cored.crt && ! tls/cored.key -nt original/cored.key ]]

expect_refusal() {
  local dir="$1"
  cp -Rp "$dir" "$dir.before"
  if bash "$init" "$dir" >log 2>&1; then
    echo "Expected refusal for $dir" >&2
    exit 1
  fi
  grep -q 'init-dev-tls:' log
  diff -rq "$dir.before" "$dir"
}

mkdir cert-only key-only
cp tls/cored.crt cert-only/
cp tls/cored.key key-only/
expect_refusal cert-only
expect_refusal key-only
for file in cored.crt cored.key; do
  cp -Rp tls "invalid-$file"
  echo 'invalid PEM' >"invalid-$file/$file"
  expect_refusal "invalid-$file"
done

# OpenSSL can accept a DER certificate, a key encrypted with an empty password,
# or a localhost common name without a DNS SAN. These won't work with Go TLS.
cp -Rp tls der
openssl x509 -in tls/cored.crt -outform DER -out der/cored.crt
expect_refusal der
cp -Rp tls encrypted
openssl pkcs8 -topk8 -in tls/cored.key -passout pass: -out encrypted/cored.key
expect_refusal encrypted
cp -Rp tls no-dns
openssl req -x509 -key tls/cored.key -subj /CN=localhost \
  -addext 'subjectAltName=IP:127.0.0.1' -out no-dns/cored.crt
expect_refusal no-dns

bash "$init" "other pair"
cp tls/cored.crt "other pair/"
expect_refusal "other pair"
cp -Rp tls insecure
chmod 644 insecure/cored.key
expect_refusal insecure
echo "Dev TLS tests passed"
