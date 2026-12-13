#!/bin/sh
# Builds and publishes what bootstrap.yml needs to run, from nothing but Alpine
# and the git repositories on the Forgejo instance: the alpine-runner and
# actions-* images and the packages in them, for the release in release.yaml.
# Packages already in the registry are kept, so a failed run can be repeated.
#
# Usage:
#   USERNAME=you PASSWORD=token ./bootstrap.sh            # everything
#   USERNAME=you PASSWORD=token ./bootstrap.sh IMAGE...   # just these images
#
# Needs podman or docker, and a token that can write packages to the packages
# and containers organisations. Set APK_SIGNING_KEY to sign the packages with
# the usual key instead of a throwaway one. SERVER overrides the instance URL.
set -eu

case ${1:-} in
-h | --help)
	sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'
	exit 0
	;;
esac

: "${USERNAME:?is not set}" "${PASSWORD:?is not set}"
export SERVER="${SERVER:-https://git.mouse-lake.ts.net}" USERNAME PASSWORD APK_SIGNING_KEY="${APK_SIGNING_KEY:-}"
here=$(cd "$(dirname "$0")" && pwd)
release=$(sed -n 's/^alpine-release: *"\(.*\)"$/\1/p' "$here/release.yaml")
[ -n "$release" ] || { echo "release.yaml names no release" >&2; exit 1; }

if [ -z "${BOOTSTRAP_CONTAINER:-}" ]; then
	engine=$(command -v podman || command -v docker) || { echo "podman or docker is required" >&2; exit 1; }
	# melange's bubblewrap sandbox needs the privileges.
	exec "$engine" run --rm --privileged --network host -v "$here:/bootstrap:ro" \
		-e BOOTSTRAP_CONTAINER=1 -e SERVER -e USERNAME -e PASSWORD -e APK_SIGNING_KEY \
		"docker.io/library/alpine:$release" /bootstrap/bootstrap.sh "$@"
fi

step() { echo "== $*" >&2; }
die() { echo "bootstrap: $*" >&2; exit 1; }
clone() { git -c advice.detachedHead=false clone -q --depth 1 "$@"; }
# curl with the credentials, kept out of the process list.
api() { printf 'user = "%s:%s"\n' "$USERNAME" "$PASSWORD" | curl -sS --retry 3 -K - "$@"; }

# Clones $2 at tag $1 of a project the recipe $3 builds, checking the commit it pins.
upstream() {
	clone -b "$1" "https://github.com/chainguard-dev/$2" "$2"
	grep -qF "expected-commit: $(git -C "$2" rev-parse HEAD)" "$3" || die "$2 $1 is not the commit $3 pins"
}

# The packages build needs the patched melange, which is itself a package.
build_melange() {
	recipe=$PWD/src/melange
	mkdir tools
	(
		cd tools
		upstream "v$(sed -n 's/^  version: //p' "$recipe/melange.yaml")" melange "$recipe/melange.yaml"
		upstream "$(sed -n 's/^ *tag: \(v[0-9.]*\)$/\1/p' "$recipe/melange.yaml")" apko "$recipe/melange.yaml"
		cp -R "$recipe/overlay/." melange
		for p in "$recipe"/patches/*.patch; do patch -s -d melange -p1 <"$p"; done
		for p in "$recipe"/patches/apko/*.patch; do patch -s -d apko -p1 <"$p"; done
		cd melange
		go mod edit -replace "chainguard.dev/apko=$PWD/../apko"
		CGO_ENABLED=0 go build -trimpath -o /usr/local/bin/melange .
	)
}

upload() {
	file=$(basename "$1")
	for _ in 1 2; do
		code=$(api -o response -w '%{http_code}' -T "$1" "$ORG_REPO")
		case $code in
		201) echo "published $file"; return ;;
		# Left over from a run that stopped part way through this package.
		409) api -f -o /dev/null -X DELETE "$ORG_REPO/x86_64/$file" ;;
		*) break ;;
		esac
	done
	die "uploading $file: HTTP $code: $(cat response)"
}

build_package() {
	recipe=src/$1/melange.yaml
	depbot migrate-alpine "src/$1" --alpine-release "$release" --forgejo-url "$SERVER" --local-repo dist
	rm -rf dist
	# The registry has no index before its first package.
	if ! curl -fsS -o /dev/null "$ORG_REPO/x86_64/APKINDEX.tar.gz" 2>/dev/null; then
		sed -i "\#$ORG_REPO\"\{0,1\}\$#d" "$recipe"
	fi
	step "$1: build"
	SOURCE_DATE_EPOCH=$(git -C "src/$1" log -1 --format=%ct) \
		melange build "$recipe" --arch x86_64 --namespace packages \
		--git-repo-url "$SERVER/packages/$1" \
		--signing-key "$PWD/keys/packages.rsa" --keyring-append "$PWD/keys/packages.rsa.pub" \
		--keyring-append "$ORG_KEY" --cache-dir "$PWD/cache" --out-dir dist
	step "$1: test"
	melange test "$recipe" --arch x86_64 --source-dir "src/$1" \
		--keyring-append "$PWD/keys/packages.rsa.pub" --keyring-append "$ORG_KEY" \
		--repository-append "$PWD/dist"
	# The package the planner looks for goes last, so it marks the recipe as done.
	main=$(ls dist/x86_64/"$2"-[0-9]*.apk)
	for apk in dist/x86_64/*.apk; do
		[ "$apk" = "$main" ] || upload "$apk"
	done
	upload "$main"
}

build_image() {
	depbot migrate-alpine "images/$1" --alpine-release "$release" --forgejo-url "$SERVER"
	from=$(sed -n 's/^ *version-from: //p' "images/$1/.forgejo/workflows/build.yml")
	step "$1: image"
	(cd "images/$1" && apko-publish -image "${SERVER#*://}/containers/$1" ${from:+-version-from "$from"})
}

mkdir -p /work/cache /work/images /work/keys
cd /work
step "installing tools"
apk add -q bubblewrap curl git go jq openssl patch
export GOTOOLCHAIN=auto
export ORG_REPO="$SERVER/api/packages/packages/alpine/v$release/main"

# The index is signed as packages@<sha256 of the DER key>.rsa.pub.
curl -fsS -o org.pub "$SERVER/api/packages/packages/alpine/key"
openssl pkey -pubin -in org.pub -outform DER -out org.der
ORG_KEY="$PWD/keys/packages@$(sha256sum org.der | cut -d' ' -f1).rsa.pub"
export ORG_KEY
mv org.pub "$ORG_KEY"

if [ $# -eq 0 ]; then
	page=1
	while names=$(curl -fsS "$SERVER/api/v1/orgs/containers/repos?limit=50&page=$page" | jq -r '.[] | if .archived then "-" else .name end') && [ -n "$names" ]; do
		# shellcheck disable=SC2046
		set -- "$@" $(echo "$names" | grep -xE 'alpine-runner|actions-.*' || true)
		page=$((page + 1))
	done
fi
[ $# -gt 0 ] || die "no images to build"
for i; do clone "$SERVER/containers/$i.git" "images/$i"; done
if [ -d images/alpine-runner ] && ! cmp -s "$ORG_KEY" "images/alpine-runner/keys/$(basename "$ORG_KEY")"; then
	die "containers/alpine-runner has another instance's package key: replace it in keys/ and apko.yaml with $SERVER/api/packages/packages/alpine/key, named $(basename "$ORG_KEY")"
fi

step "building depbot"
clone "$SERVER/private/depbot.git" depbot-src
CGO_ENABLED=0 go build -C depbot-src -o /usr/local/bin/depbot ./cmd/depbot
depbot alpine-bootstrap-prepare src --alpine-release "$release" --forgejo-url "$SERVER" --images images >/dev/null

if [ -s plan.tsv ]; then
	step "building melange"
	build_melange
	if [ -n "$APK_SIGNING_KEY" ]; then
		(umask 077 && printf '%s\n' "$APK_SIGNING_KEY" >keys/packages.rsa)
		openssl rsa -in keys/packages.rsa -pubout -out keys/packages.rsa.pub 2>/dev/null
	else
		melange keygen keys/packages.rsa
	fi
	unset APK_SIGNING_KEY
	while read -r repo pkg _ <&3; do build_package "$repo" "$pkg"; done 3<plan.tsv
fi

step "installing apko"
cp "$ORG_KEY" /etc/apk/keys/
echo "$ORG_REPO" >>/etc/apk/repositories
apk add -q --update-cache apko apko-publish
printf '%s' "$PASSWORD" | apko login "${SERVER#*://}" -u "$USERNAME" --password-stdin
for i; do build_image "$i"; done
step "done: bootstrap.yml can now run"
