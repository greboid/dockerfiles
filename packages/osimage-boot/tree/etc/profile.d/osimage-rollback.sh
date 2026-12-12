case $- in *i*) ;; *) return 0 ;; esac

# /etc/motd is read-only, so the rollback warning is printed at login instead.
__osimage_rollback() {
	_b=$(tr ' ' '\n' </proc/cmdline | sed -n 's/^composefs\.digest=[^:]*://p')
	[ -n "$_b" ] || return 0
	for _f in /var/lib/osimage/auto-rollback/*; do
		[ -f "$_f" ] && [ "$(cat "$_f" 2>/dev/null)" = "$_b" ] || continue
		_d=${_f##*/}
		printf '\033[1;31m!! Automatic rollback at %s: deployment %.12s failed its boot check.\033[0m\n' "$(date -r "$_f" '+%Y-%m-%d %H:%M')" "$_d"
		printf '\033[31m   Running previous deployment %.12s. Details: journalctl -u osimage-rollback-failed-boot\033[0m\n\n' "$_b"
	done
}
__osimage_rollback
unset -f __osimage_rollback
unset _b _f _d
