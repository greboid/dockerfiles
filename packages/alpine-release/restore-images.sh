#!/bin/sh
# Makes the images of stacks available while the Forgejo registry is down: pulls
# them from their GHCR mirrors and tags them with the names the stacks use.
# Images already on the host are kept.
#
# Usage:
#   ./restore-images.sh STACK_DIR...           # e.g. ~/stacks/git
#   ./restore-images.sh --check STACK_DIR...   # compare the mirrors to Forgejo
#
# Restoring needs docker or podman, checking needs curl. Images outside the
# containers and greboid organisations have no mirror and are only listed.
# --check fails if a mirror is missing, not public or, for containers, older.
set -eu

registry=git.mouse-lake.ts.net

check=
case ${1:-} in
-h | --help | '')
	sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'
	exit 0
	;;
--check)
	check=1
	shift
	;;
esac
[ $# -gt 0 ] || { echo "no stack named" >&2; exit 2; }

# Prints the images of compose services and jobs, and of runner labels.
images() {
	for dir; do
		[ -d "$dir" ] || { echo "$dir is not a directory" >&2; return 1; }
		find "$dir" -maxdepth 1 -type f \( -name '*.yml' -o -name '*.yaml' \) -exec \
			sed -nE "s#^ *(image: *|- *['\"]?[^ ]*:docker://)['\"]?($registry/[^ '\"]+).*#\2#p" {} +
	done | sed -E 's#(/[^/:@]+)$#\1:latest#' | sort -u
}

mirror() {
	case $1 in
	"$registry"/containers/*) echo "ghcr.io/greboid/dockerfiles/${1#"$registry"/containers/}" ;;
	"$registry"/greboid/*) echo "ghcr.io/greboid/${1#"$registry"/greboid/}" ;;
	esac
}

# Prints the digest of image $1, read without credentials.
digest() {
	host=${1%%/*}
	name=${1#*/}
	tag=${name##*:}
	name=${name%:*}
	case $host in
	ghcr.io) auth="https://ghcr.io/token?service=ghcr.io" ;;
	*) auth="https://$host/v2/token?service=container_registry" ;;
	esac
	token=$(curl -fsS --retry 3 -m 30 "$auth&scope=repository:$name:pull" | sed -n 's/.*"token": *"\([^"]*\)".*/\1/p') || return 1
	printf 'header = "Authorization: Bearer %s"\n' "$token" |
		curl -fsS --retry 3 -m 30 -K - -o /dev/null -D - \
			-H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json' \
			"https://$host/v2/$name/manifests/$tag" |
		tr -d '\r' | sed -n 's/^[Dd]ocker-[Cc]ontent-[Dd]igest: *//p'
}

# Prints "same" or "older", or fails if the mirror cannot be read.
compare() {
	ours=$(digest "$1")
	[ -n "$ours" ] || { echo "cannot read $1" >&2; return 1; }
	theirs=$(digest "$2")
	[ -n "$theirs" ] || return 1
	if [ "$ours" = "$theirs" ]; then echo same; else echo older; fi
}

list=$(images "$@")
[ -n "$list" ] || { echo "no images of $registry in $*" >&2; exit 1; }

if [ -z "$check" ]; then
	# docker first: hosts that run the stacks may have podman as well.
	engine=$(command -v docker || command -v podman) || { echo "docker or podman is required" >&2; exit 1; }
fi

failed=0
for image in $list; do
	from=$(mirror "$image")
	if [ -z "$from" ]; then
		echo "not mirrored: $image"
	elif [ -n "$check" ]; then
		result=$(compare "$image" "$from") || result="missing or not public"
		if [ "$result" = older ]; then
			# It may be being published.
			sleep 20
			result=$(compare "$image" "$from") || result="missing or not public"
		fi
		echo "$result: $from"
		case $result:$image in
		same:* | older:"$registry"/greboid/*) ;;
		*) failed=1 ;;
		esac
	elif "$engine" image inspect "$image" >/dev/null 2>&1; then
		echo "kept: $image"
	elif "$engine" pull -q "$from" >/dev/null && "$engine" tag "$from" "$image"; then
		echo "restored: $image"
	else
		echo "failed: $image from $from"
		failed=1
	fi
done
exit $failed
