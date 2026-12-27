#!/bin/sh
# Restores a `forgejo dump` tar into new volumes for the git stack and starts
# Forgejo on them without outbound network access, so the data can be checked
# before it pushes to its mirrors and calls its webhooks.
#
# Usage:
#   ./restore-forgejo.sh STACK_DIR DUMP.tar   # e.g. ~/stacks/git forgejo-dump.tar
#   ./restore-forgejo.sh --finish             # stop it, keeping the volumes
#
# Needs docker or podman and the stack's images, see restore-images.sh. The
# volumes are named after the directory of the stack and must not exist. They
# are removed again if the restore fails. Packages are not in the dump: the
# registry is left empty, with its signing keys.
set -eu

name=forgejo-restore

die() {
	echo "$*" >&2
	exit 1
}

# docker first: hosts that run the stacks may have podman as well.
engine=$(command -v docker || command -v podman) || die "docker or podman is required"

remove_containers() {
	"$engine" rm -f "$name-forgejo" "$name-db" >/dev/null 2>&1 || true
	"$engine" network rm "$name" >/dev/null 2>&1 || true
}

case ${1:-} in
-h | --help | '')
	sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'
	exit 0
	;;
--finish)
	"$engine" stop -t 60 "$name-forgejo" "$name-db" >/dev/null
	remove_containers
	echo "stopped, the volumes are ready for the stack"
	exit 0
	;;
esac
[ $# -eq 2 ] || die "usage: $0 STACK_DIR DUMP.tar"

stack=$(cd "$1" && pwd)
dump=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
compose=$stack/compose.yml
[ -f "$compose" ] || die "no $compose"
[ -r "$dump" ] || die "cannot read $dump"
project=$(basename "$stack")

# Prints the lines of service $1.
service() {
	awk -v name="$1" '
		/^[^ #]/ { services = /^services:/ }
		services && /^  [^ #]/ { found = $1 == name ":"; next }
		found' "$compose"
}

image() {
	service "$1" | sed -n 's/^    image: *//p'
}

# Prints the name of the volume service $1 mounts at $2.
volume() {
	service "$1" | sed -nE "s#^ *- *([a-zA-Z0-9_.-]+):$2\$#\1#p"
}

forgejo_image=$(image forgejo)
db_image=$(image db)
data=$(volume forgejo /data)
dumps=$(volume forgejo /dumps)
db=$(volume db /var/lib/postgresql/data)
for value in "$forgejo_image" "$db_image" "$data" "$dumps" "$db"; do
	[ -n "$value" ] || die "cannot read the images and volumes of forgejo and db from $compose"
done
helper=git.mouse-lake.ts.net/containers/alpine
for i in "$forgejo_image" "$db_image" "$helper"; do
	"$engine" image inspect "$i" >/dev/null 2>&1 || die "no image $i, run restore-images.sh first"
done
for v in "$data" "$dumps" "$db"; do
	! "$engine" volume inspect "${project}_$v" >/dev/null 2>&1 || die "volume ${project}_$v exists already"
done
for c in forgejo db; do
	! "$engine" container inspect "$name-$c" >/dev/null 2>&1 || die "$name-$c exists already, run $0 --finish"
done

# The locale has to be that of the stack when the database is created.
set --
for v in $(service db | sed -nE 's/^ *- *((LANG|LC_[A-Z]+|TZ)=.*)/\1/p'); do
	set -- "$@" -e "$v"
done

restored=
cleanup() {
	[ -z "$restored" ] || return 0
	echo "restore failed, removing its containers and volumes" >&2
	remove_containers
	for v in "$data" "$dumps" "$db"; do
		"$engine" volume rm "${project}_$v" >/dev/null 2>&1 || true
	done
}
trap cleanup EXIT
trap 'exit 1' INT TERM

for v in "$data" "$dumps" "$db"; do
	"$engine" volume create --label "com.docker.compose.project=$project" \
		--label "com.docker.compose.volume=$v" "${project}_$v" >/dev/null
done

echo "unpacking $dump"
# Tables are dumped before the ones their foreign keys reference, so the keys
# are moved to the end.
"$engine" run --rm -i --pull never --network none --user 0 --entrypoint sh \
	-v "$dump:/dump.tar:ro" -v "${project}_$data:/data" -v "${project}_$dumps:/dumps" \
	"$helper" -eu <<'EOF'
mkdir /data/restore
cd /data/restore
tar -xf /dump.tar
grep -q '^ROOT = /data/data/forgejo-repositories$' custom/conf/app.ini ||
	{ echo "app.ini has another repository root" >&2; exit 1; }
mv custom data /data/
mv repos /data/data/forgejo-repositories
LC_ALL=C awk '
/^CREATE TABLE IF NOT EXISTS "public"\./ {
	match($0, /"public"\."[^"]+"/)
	table = substr($0, RSTART, RLENGTH)
	while (match($0, /, CONSTRAINT "[^"]+" FOREIGN KEY \("[^"]+"\) REFERENCES "public"\."[^"]+" \("[^"]+"\)/)) {
		keys[++n] = "ALTER TABLE " table " ADD " substr($0, RSTART + 2, RLENGTH - 2) ";"
		$0 = substr($0, 1, RSTART - 1) substr($0, RSTART + RLENGTH)
	}
}
{ print }
END { for (i = 1; i <= n; i++) print keys[i] }
' forgejo-db.sql >/dumps/restore.sql
cd /
rm -r /data/restore
chown -R 65532:65532 /data /dumps
EOF

# Prints database setting $1. Forgejo reads app.ini, not the FORGEJO__ variables
# of the stack.
setting() {
	"$engine" run --rm --pull never --network none --user 0 --entrypoint cat \
		-v "${project}_$data:/data:ro" "$helper" /data/custom/conf/app.ini |
		awk -v key="$1" '
			/^\[/ { section = $0 }
			section == "[database]" && $1 == key { sub(/^[^=]*= */, ""); print; exit }' |
		sed -E 's/^`(.*)`$/\1/; s/^"(.*)"$/\1/'
}

db_host=$(setting HOST)
db_name=$(setting NAME)
POSTGRES_USER=$(setting USER)
POSTGRES_PASSWORD=$(setting PASSWD)
export POSTGRES_USER POSTGRES_PASSWORD
[ -n "$db_host" ] && [ -n "$db_name" ] && [ -n "$POSTGRES_USER" ] && [ -n "$POSTGRES_PASSWORD" ] ||
	die "app.ini lacks database settings"

sql() {
	"$engine" exec -i "$name-db" psql -h 127.0.0.1 -U "$POSTGRES_USER" -d "$db_name" -q -v ON_ERROR_STOP=1 "$@"
}

# Internal networks have no route out.
"$engine" network create --internal "$name" >/dev/null
"$engine" run -d --pull never --name "$name-db" --network "$name" --network-alias "${db_host%:*}" \
	-e POSTGRES_USER -e POSTGRES_PASSWORD "$@" \
	-v "${project}_$db:/var/lib/postgresql/data" -v "${project}_$dumps:/dumps:ro" "$db_image" >/dev/null
tries=60
until sql -c 'SELECT 1' >/dev/null 2>&1; do
	tries=$((tries - 1))
	[ $tries -gt 0 ] || { "$engine" logs "$name-db" >&2; die "the database did not start"; }
	sleep 1
done

echo "importing the database"
# The dump has the records of packages but not their files. With the records,
# downloads fail and identical files cannot be published again.
sql --single-transaction -o /dev/null -f /dumps/restore.sql \
	-c 'TRUNCATE package, package_version, package_file, package_blob, package_blob_upload, package_property'
"$engine" run --rm --pull never --network none --user 0 --entrypoint rm \
	-v "${project}_$dumps:/dumps" "$helper" /dumps/restore.sql

echo "checking the repositories"
repos=$(sql -tA -c "SELECT lower(owner_name) || '/' || lower_name FROM repository")
[ -n "$repos" ] || die "the database has no repositories"
printf '%s\n' "$repos" | "$engine" run --rm -i --pull never --network none --user 0 --entrypoint sh \
	-v "${project}_$data:/data:ro" "$helper" -c '
		rc=0
		while read -r repo; do
			[ -f "/data/data/forgejo-repositories/$repo.git/HEAD" ] || { echo "missing: $repo" >&2; rc=1; }
		done
		exit $rc'

echo "starting Forgejo"
"$engine" run -d --pull never --init --name "$name-forgejo" --network "$name" \
	-v "${project}_$data:/data" -v "${project}_$dumps:/dumps" "$forgejo_image" >/dev/null
tries=60
until "$engine" exec "$name-forgejo" /usr/bin/healthprobe http://127.0.0.1:3000/api/healthz >/dev/null 2>&1; do
	tries=$((tries - 1))
	[ $tries -gt 0 ] || { "$engine" logs --tail 30 "$name-forgejo" >&2; die "Forgejo did not start"; }
	sleep 1
done
restored=1

ip=$("$engine" inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name-forgejo")
cat <<EOF
restored $(printf '%s\n' "$repos" | wc -l) repositories

Forgejo runs at http://$ip:3000, reachable from this host only and without
outbound access. To log in without the OIDC provider, set a password with:

  $(basename "$engine") exec $name-forgejo /usr/bin/forgejo admin user change-password --username NAME --password PASSWORD

Once the data is checked and the old instance is off, run "$0 --finish" and
start the stack. Push mirrors and webhooks resume then.
EOF
