#!/usr/bin/env bash
# Prepare the dev Compose bind mount on the host. Requires OpenSSL 1.1.1+.
# Usage: bash deploy/compose/init-dev-tls.sh [output-directory]
set -euo pipefail
umask 077

die() { echo "init-dev-tls: $*" >&2; exit 1; }
[[ $# -le 1 ]] || die "Usage: bash $0 [output-directory]"
command -v openssl >/dev/null || die "Install OpenSSL 1.1.1 or newer."
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
dir="${1:-$root/tls}"
mkdir -p -- "$dir"
cd -- "$dir"

valid_pair() {
  local cert="$1/cored.crt" key="$1/cored.key" cert_pub key_pub
  # Trust this leaf only for this check. Verify dates, usage and both names.
  openssl verify -trusted "$cert" -partial_chain -purpose sslserver \
    -verify_hostname localhost -verify_ip 127.0.0.1 "$cert" >/dev/null || return 1
  # Go requires a DNS SAN (no common-name fallback) and unencrypted PEM files.
  openssl x509 -in "$cert" -inform PEM -noout -ext subjectAltName |
    grep -Eiq '(^|[[:space:]])DNS:localhost(,|[[:space:]]|$)' || return 1
  grep -Eq '^(-----BEGIN ENCRYPTED PRIVATE KEY|Proc-Type: .*ENCRYPTED)' "$key" && return 1
  openssl pkey -in "$key" -inform PEM -passin pass: -check -noout >/dev/null || return 1
  cert_pub="$(openssl x509 -in "$cert" -noout -pubkey)" || return 1
  key_pub="$(openssl pkey -in "$key" -inform PEM -passin pass: -pubout)" || return 1
  [[ "$cert_pub" == "$key_pub" ]]
}

if [[ -e cored.crt || -L cored.crt || -e cored.key || -L cored.key ]]; then
  [[ -f cored.crt && -f cored.key ]] ||
    die "Incomplete TLS pair in $PWD. Restore both cored.crt and cored.key or move them aside."
  valid_pair . ||
    die "Invalid local TLS pair in $PWD. Refusing to overwrite cored.crt or cored.key."
  mode="$(stat -Lc %a cored.key 2>/dev/null || stat -Lf %Lp cored.key)"
  [[ "$mode" == *00 ]] || die "Restrict key permissions with chmod 600 '$PWD/cored.key'."
  echo "Reusing dev TLS pair in $PWD"
  exit 0
fi

tmp="$(mktemp -d .init-dev-tls.XXXXXX)"
trap 'rm -rf -- "$tmp"' EXIT
openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes \
  -x509 -sha256 -days 365 -subj '/CN=localhost' \
  -addext 'basicConstraints=critical,CA:FALSE' \
  -addext 'extendedKeyUsage=serverAuth' \
  -addext 'subjectAltName=DNS:localhost,IP:127.0.0.1,IP:::1' \
  -keyout "$tmp/cored.key" -out "$tmp/cored.crt"
chmod 600 "$tmp/cored.key"
valid_pair "$tmp" || die "Could not validate the generated TLS pair."

# Publish without replacing any files that appeared during generation.
ln "$tmp/cored.key" .
if ! ln "$tmp/cored.crt" .; then
  [[ ! cored.key -ef "$tmp/cored.key" ]] || rm cored.key
  die "Could not install cored.crt in $PWD."
fi
echo "Created self-signed dev TLS pair in $PWD"
