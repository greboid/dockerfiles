#!/bin/sh
# Runs the installed script against stub commands. Modifies /usr, /boot and
# /run, so only run it in the melange test sandbox.
set -eu

t=$(mktemp -d)
dropin=/usr/lib/systemd/system/docker.service.d/drover.conf
mkdir -p "$t/bin" /boot /usr/share/kernel/rpi /usr/share/osimage-upgrade/live \
	/usr/libexec/drover /run/systemd/system "${dropin%/*}"
export T="$t" PATH="$t/bin:$PATH"

cat > "$t/bin/apk" <<'STUB'
#!/bin/sh
case "$*" in
	*update) exit 0 ;;
	*upgrade)
		[ ! -e "$T/newdropin" ] || cp "$T/newdropin" /usr/lib/systemd/system/docker.service.d/drover.conf
		cp "$T/new" "$T/installed"; exit "$(cat "$T/rc")"
		;;
	list*) cat "$T/installed" ;;
esac
STUB
cat > "$t/bin/systemctl" <<'STUB'
#!/bin/sh
case "$*" in
	*ActiveState*) cat "$T/active" ;;
	*ExecMainStartTimestamp*) cat "$T/started" ;;
	*) echo "$*" >> "$T/systemctl" ;;
esac
case "$*" in *restart*) exit "$(cat "$T/restartrc")" ;; esac
STUB
printf '#!/bin/sh\necho 1-rpi\n' > "$t/bin/uname"
printf '#!/bin/sh\ncat "$T/uid"\n' > "$t/bin/id"
printf '#!/bin/sh\necho "doas $*"\n' > "$t/bin/doas"
echo 0 > "$t/uid"
chmod +x "$t"/bin/*

echo '{"units":["cfg.service"]}' > /usr/share/osimage-upgrade/live/cfg.json
echo '{"units":["drover.service"]}' > /usr/share/osimage-upgrade/live/drover.json
echo '{"units":[]}' > /usr/share/osimage-upgrade/live/nounits.json

initramfs() {
	rm -rf "$t/root"
	mkdir -p "$t/root/usr/lib/modules/$1/kernel"
	(cd "$t/root" && find . | cpio -o -H newc 2>/dev/null | gzip) > /boot/initramfs-rpi
}

# run DESCRIPTION EXPECTED(reboot|none|fail) UPGRADED-MANIFEST
run() {
	printf 'cfg 1\ndrover 1\nnano 1\nnounits 1\n' > "$t/installed"
	printf "$3" > "$t/new"
	: > "$t/systemctl"
	got=none
	"$(command -v alpine-upgrade)" > "$t/out" 2>&1 || got=fail
	if grep -qx reboot "$t/systemctl"; then got=reboot; fi
	if [ "$got" != "$2" ]; then
		echo "FAIL: $1: expected $2, got $got"
		cat "$t/out"
		exit 1
	fi
	echo "ok: $1"
}

same='cfg 1\ndrover 1\nnano 1\nnounits 1\n'
echo 0 > "$t/rc"
echo 0 > "$t/restartrc"
echo inactive > "$t/active"
echo @1 > "$t/started"
touch /usr/libexec/drover/drover
echo 1 > "$dropin"
echo 1-rpi > /usr/share/kernel/rpi/kernel.release
initramfs 1-rpi

run 'nothing upgraded' none "$same"
run 'unrelated package upgraded' none 'cfg 1\ndrover 1\nnano 2\nnounits 2\n'

echo 1 > "$t/rc"
run 'failed upgrade does not reboot' fail 'cfg 2\ndrover 1\nnano 1\nnounits 1\n'
echo 0 > "$t/rc"
run 'reboot stays pending after a failed upgrade' reboot 'cfg 2\ndrover 1\nnano 1\nnounits 1\n'
rm -rf /run/alpine-upgrade
run 'live config upgraded' reboot 'cfg 2\ndrover 1\nnano 1\nnounits 1\n'
rm -rf /run/alpine-upgrade

echo 2-rpi > /usr/share/kernel/rpi/kernel.release
run 'kernel without matching initramfs' fail "$same"
initramfs 2-rpi
run 'kernel upgraded' reboot "$same"

echo 1-rpi > /usr/share/kernel/rpi/kernel.release
initramfs 1-rpi
echo '/dev/x /boot vfat rw,nofail 0 2' > /etc/fstab
run 'unmounted /boot' fail "$same"
rm /etc/fstab

# restarts DESCRIPTION EXPECTED-LINES
restarts() {
	got=$(grep restart "$t/systemctl" | tr '\n' ' ' || true)
	[ "$got" = "$2" ] || { echo "FAIL: $1: expected '$2', got '$got'"; exit 1; }
	echo "ok: $1"
}
both='restart drover-plugin.service restart drover.service '
upgraded='cfg 1\ndrover 2\nnano 1\nnounits 1\n'

echo active > "$t/active"
run 'drover upgraded' none "$upgraded"
restarts 'drover upgraded restarts it' "$both"

echo "@$(($(date +%s) + 60))" > "$t/started"
run 'drover already restarted' none "$upgraded"
restarts 'drover is not restarted twice' ''

echo @1 > "$t/started"
echo inactive > "$t/active"
run 'stopped drover upgraded' none "$upgraded"
restarts 'stopped drover stays stopped' ''

echo active > "$t/active"
echo 1 > "$t/restartrc"
run 'drover fails to restart' reboot "$upgraded"
rm -rf /run/alpine-upgrade
echo 0 > "$t/restartrc"

echo 2 > "$t/newdropin"
run 'drover changed docker.service' reboot "$upgraded"
rm -rf /run/alpine-upgrade "$t/newdropin"

hook=/etc/apk/commit_hooks.d/restart-drover
: > "$t/systemctl"
"$hook" pre-commit
restarts 'pre-commit does nothing' ''
"$hook" post-commit
restarts 'post-commit does not wait' '--no-block restart drover-plugin.service --no-block restart drover.service '
echo 1 > "$t/restartrc"
"$hook" post-commit || { echo 'FAIL: hook failure reached apk'; exit 1; }
echo 'ok: hook failure does not reach apk'

echo 1000 > "$t/uid"
[ "$(upgrade)" = 'doas /usr/bin/upgrade' ] || { echo 'FAIL: upgrade does not use doas'; exit 1; }
echo 'ok: upgrade uses doas for other users'
