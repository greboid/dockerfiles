#!/bin/sh
# Publish the action images by hand from the containers/actions-<name>
# apko configs, as :latest. Use it when CI cannot build them, e.g. a
# broken git-checkout or docker-login image blocks the fix.
#
# Usage:
#   ./bootstrap.sh                    # publish every action image
#   ./bootstrap.sh go-build go-test   # just these actions
#
# Needs a patched apko (plain upstream apko fails against Forgejo), git
# and openssl. Credentials (login is skipped when PASSWORD is empty):
#   USERNAME=you PASSWORD=... ./bootstrap.sh
set -eu

SERVER=${SERVER:-https://git.mouse-lake.ts.net}
REGISTRY=${SERVER#*://}
APKO=${APKO:-apko}

ACTIONS='git-checkout go-setup node-setup apko-changelog docker-login docker-build docker-push go-build go-test go-vet go-lint git-commit git-try-push release package-latest oidc-token'

case ${1:-} in
-h | --help)
	sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'
	exit 0
	;;
esac
if [ $# -gt 0 ]; then
	ACTIONS="$*"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The org index is signed as packages@<sha256 of the DER key>.rsa.pub;
# apko matches the key by that filename.
curl -fsSL -o "$work/org.rsa.pub" "$SERVER/api/packages/packages/alpine/key"
hash=$(openssl pkey -pubin -in "$work/org.rsa.pub" -outform DER | sha256sum | cut -d' ' -f1)
key="$work/packages@$hash.rsa.pub"
mv "$work/org.rsa.pub" "$key"

if [ -n "${PASSWORD:-}" ]; then
	printf '%s' "$PASSWORD" | "$APKO" login "$REGISTRY" -u "${USERNAME:?USERNAME required with PASSWORD}" --password-stdin
else
	echo "PASSWORD not set; assuming $REGISTRY is already logged in" >&2
fi

for a in $ACTIONS; do
	echo "== $a" >&2
	git clone -q --depth 1 "$SERVER/containers/actions-$a.git" "$work/$a"
	"$APKO" publish -k "$key" --sbom=false "$work/$a/apko.yaml" "$REGISTRY/containers/actions-$a:latest"
done
