#!/bin/sh
# Run a command with the key in SECUREBOOT_KEY available as the files that
# seal.sh and build-installer-iso.sh sign with. Without a key they do not sign.
set -eu

[ -n "${SECUREBOOT_KEY:-}" ] || exec "$@"

SECUREBOOT_CERTIFICATE="$(cd "$(dirname "$0")" && pwd)/keys/secureboot.crt"
SECUREBOOT_PRIVATE_KEY="$(mktemp)"
trap 'rm -f "$SECUREBOOT_PRIVATE_KEY"' EXIT
printf '%s\n' "$SECUREBOOT_KEY" > "$SECUREBOOT_PRIVATE_KEY"
unset SECUREBOOT_KEY
export SECUREBOOT_PRIVATE_KEY SECUREBOOT_CERTIFICATE
"$@"
