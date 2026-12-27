#!/bin/sh
# Builds and publishes the images a stack in servers/stacks runs, its runner's job
# image included, and the packages in them, for the release in release.yaml, from
# nothing but Alpine and the git repositories on the Forgejo instance.
# Packages already in the registry are kept, so a failed run can be repeated.
# Packages are built for this machine's architecture. Images are published for
# every architecture they list as well, whose packages must be in the registry:
# with an empty registry, run it on arm64 first.
#
# On x86_64 the stack is git. On arm64 it is armrunner, and only packages are
# published, with those of its host (pi-host). The images are then built on
# x86_64, by this script or their own workflows.
#
# Usage:
#   USERNAME=you PASSWORD=token ./bootstrap.sh            # the default set
#   USERNAME=you PASSWORD=token ./bootstrap.sh IMAGE...   # just these images
#   PLAN_ONLY=1 ./bootstrap.sh                            # check the default set
#
# Needs podman or docker, and a token that can write packages to the packages
# and containers organisations. Set APK_SIGNING_KEY to sign the packages with
# the usual key instead of a throwaway one. SERVER overrides the instance URL.
# STACK names another stack. EXTRA_PACKAGES names packages to build that no image
# needs. PACKAGES_ONLY=1 stops before the images. PLAN_ONLY=1 only prints what an
# empty registry would need, and fails if it could not be built; APK_ARCH then
# picks the architecture.
set -eu

case ${1:-} in
-h | --help)
	sed -n '2,25p' "$0" | sed 's/^# \{0,1\}//'
	exit 0
	;;
esac

PLAN_ONLY="${PLAN_ONLY:-}"
[ -n "$PLAN_ONLY" ] || : "${USERNAME:?is not set}" "${PASSWORD:?is not set}"
export SERVER="${SERVER:-https://git.mouse-lake.ts.net}" USERNAME="${USERNAME:-}" PASSWORD="${PASSWORD:-}" APK_SIGNING_KEY="${APK_SIGNING_KEY:-}" PACKAGES_ONLY="${PACKAGES_ONLY:-}" EXTRA_PACKAGES="${EXTRA_PACKAGES:-}" STACK="${STACK:-}" PLAN_ONLY APK_ARCH="${APK_ARCH:-}"
here=$(cd "$(dirname "$0")" && pwd)
release=$(sed -n 's/^alpine-release: *"\(.*\)"$/\1/p' "$here/release.yaml")
[ -n "$release" ] || { echo "release.yaml names no release" >&2; exit 1; }

if [ -z "${BOOTSTRAP_CONTAINER:-}" ]; then
	engine=$(command -v podman || command -v docker) || { echo "podman or docker is required" >&2; exit 1; }
	# melange's bubblewrap sandbox needs the privileges.
	exec "$engine" run --rm --privileged --network host -v "$here:/bootstrap:ro" \
		-e BOOTSTRAP_CONTAINER=1 -e SERVER -e USERNAME -e PASSWORD -e APK_SIGNING_KEY -e PACKAGES_ONLY -e EXTRA_PACKAGES -e STACK -e PLAN_ONLY -e APK_ARCH \
		"docker.io/library/alpine:$release" /bootstrap/bootstrap.sh "$@"
fi

step() { echo "== $*" >&2; }
die() { echo "bootstrap: $*" >&2; exit 1; }
clone() { git -c advice.detachedHead=false clone -q --depth 1 "$@"; }
# Lists $arch in the recipe or image config $1, if it is not there yet.
add_arch() {
	grep -qE "^ +- $arch\$" "$1" || sed -i "s/^\( *\)- x86_64\$/&\n\1- $arch/" "$1"
	grep -qE "^ +- $arch\$" "$1" || die "$1 does not list its architectures"
}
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

# Installs the published melange, unless this run is to build a newer one.
install_melange() {
	! cut -f1 plan.tsv | grep -qxE 'melange|melange-build' || return 1
	step "installing melange"
	cp "$ORG_KEY" /etc/apk/keys/
	# Tagged, as Alpine has an unpatched melange.
	echo "@org $ORG_REPO" >>/etc/apk/repositories
	apk add -q --update-cache melange@org melange-build@org && return
	sed -i '/^@org /d' /etc/apk/repositories
	return 1
}

upload() {
	file=$(basename "$1")
	for _ in 1 2; do
		code=$(api -o response -w '%{http_code}' -T "$1" "$ORG_REPO")
		case $code in
		201) echo "published $file"; return ;;
		# Left over from a run that stopped part way through this package.
		409) api -f -o /dev/null -X DELETE "$ORG_REPO/$arch/$file" ;;
		*) break ;;
		esac
	done
	die "uploading $file: HTTP $code: $(cat response)"
}

build_package() {
	recipe=src/$1/melange.yaml
	add_arch "$recipe"
	# The go recipe names its build host.
	sed -i "s/GOHOSTARCH=amd64/GOHOSTARCH=$(go env GOARCH)/" "$recipe"
	depbot migrate-alpine "src/$1" --alpine-release "$release" --forgejo-url "$SERVER" --local-repo dist
	rm -rf dist
	# The registry has no index before its first package.
	if ! curl -fsS -o /dev/null "$ORG_REPO/$arch/APKINDEX.tar.gz" 2>/dev/null; then
		sed -i "\#$ORG_REPO\"\{0,1\}\$#d" "$recipe"
	fi
	step "$1: build and test"
	GOMODCACHE="$PWD/cache" melange-build -config "$recipe" -out-dir dist \
		-git-repo-url "$SERVER/packages/$1"
	# The package the planner looks for goes last, so it marks the recipe as done.
	main=$(ls dist/"$arch/$2"-[0-9]*.apk)
	for apk in dist/"$arch"/*.apk; do
		[ "$apk" = "$main" ] || upload "$apk"
	done
	upload "$main"
}

build_image() {
	add_arch "images/$1/apko.yaml"
	depbot migrate-alpine "images/$1" --alpine-release "$release" --forgejo-url "$SERVER"
	from=$(sed -n 's/^ *version-from: //p' "images/$1/.forgejo/workflows/build.yml")
	step "$1: image"
	(cd "images/$1" && apko-publish -image "${SERVER#*://}/containers/$1" ${from:+-version-from "$from"})
}

arch=$(apk --print-arch)
[ -z "$PLAN_ONLY" ] || arch=${APK_ARCH:-$arch}
# The architecture depbot reads indexes for.
export APK_ARCH="$arch"
if [ $# -eq 0 ]; then
	case $arch in
	aarch64)
		STACK="${STACK:-armrunner}"
		PACKAGES_ONLY=1
		EXTRA_PACKAGES="${EXTRA_PACKAGES:-pi-host}"
		;;
	*) STACK="${STACK:-git}" ;;
	esac
fi
mkdir -p /work/cache /work/images /work/keys
cd /work
# CI's image already has what planning needs.
if [ -z "$PLAN_ONLY" ] || ! command -v git >/dev/null || ! command -v go >/dev/null; then
	step "installing tools"
	apk add -q bubblewrap curl git go openssl patch
fi
export GOTOOLCHAIN=auto
export ORG_REPO="$SERVER/api/packages/packages/alpine/v$release/main"

step "building depbot"
clone "$SERVER/private/depbot.git" depbot-src
CGO_ENABLED=0 go build -C depbot-src -o /usr/local/bin/depbot ./cmd/depbot

if [ $# -eq 0 ]; then
	clone "$SERVER/servers/stacks.git" stacks
	images=$(depbot alpine-bootstrap-images "stacks/$STACK")
	# shellcheck disable=SC2086
	set -- $images
fi
for i; do clone "$SERVER/containers/$i.git" "images/$i"; done

if [ -n "$EXTRA_PACKAGES" ]; then
	# depbot plans what the configs under images need.
	mkdir images/extra-packages
	# shellcheck disable=SC2086
	{ printf 'contents:\n  packages:\n'; printf '    - %s\n' $EXTRA_PACKAGES; } >images/extra-packages/apko.yaml
fi

if [ -n "$PLAN_ONLY" ]; then
	depbot alpine-bootstrap-prepare src --alpine-release "$release" --forgejo-url "$SERVER" --images images --assume-empty >&2
	step "done: an empty registry can be filled for $arch"
	exit 0
fi

# The index is signed as packages@<sha256 of the DER key>.rsa.pub.
curl -fsS -o org.pub "$SERVER/api/packages/packages/alpine/key"
openssl pkey -pubin -in org.pub -outform DER -out org.der
ORG_KEY="$PWD/keys/packages@$(sha256sum org.der | cut -d' ' -f1).rsa.pub"
export ORG_KEY
mv org.pub "$ORG_KEY"

if [ -d images/alpine-runner ] && ! cmp -s "$ORG_KEY" "images/alpine-runner/keys/$(basename "$ORG_KEY")"; then
	die "containers/alpine-runner has another instance's package key: replace it in keys/ and apko.yaml with $SERVER/api/packages/packages/alpine/key, named $(basename "$ORG_KEY")"
fi

depbot alpine-bootstrap-prepare src --alpine-release "$release" --forgejo-url "$SERVER" --images images >&2

if [ -s plan.tsv ]; then
	if ! install_melange; then
		step "building melange"
		build_melange
		go build -C src/melange-build -o /usr/local/bin/melange-build ./cmd/melange-build
	fi
	while read -r repo pkg _ <&3; do build_package "$repo" "$pkg"; done 3<plan.tsv
	unset APK_SIGNING_KEY
fi

if [ -n "$PACKAGES_ONLY" ]; then
	step "done: the $arch packages are published"
	exit 0
fi

step "installing apko"
cp "$ORG_KEY" /etc/apk/keys/
echo "$ORG_REPO" >>/etc/apk/repositories
apk add -q --update-cache apko apko-publish
printf '%s' "$PASSWORD" | apko login "${SERVER#*://}" -u "$USERNAME" --password-stdin
for i; do build_image "$i"; done
step "done: bootstrap.yml can now run"
