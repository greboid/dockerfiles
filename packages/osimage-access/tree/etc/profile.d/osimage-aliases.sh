case $- in *i*) ;; *) return 0 ;; esac

# Only enable --color where the installed implementation accepts it (busybox grep/diff/ip do not).
ls --color=auto / >/dev/null 2>&1 && alias ls='ls --color=auto'
echo x | grep --color=auto -q x 2>/dev/null && alias grep='grep --color=auto'
diff --color=auto /dev/null /dev/null >/dev/null 2>&1 && alias diff='diff --color=auto'
ip -color=auto link show lo >/dev/null 2>&1 && alias ip='ip -color=auto'

alias dus='du -sh * | sort -h'
alias wget='wget -c'
alias free='free -h'
alias mnt="mount | awk '{ printf \"%s\t%s\n\", \$1, \$3 }' | column -t | grep -e ^/dev/ | sort"

df() {
	command df "$@" | awk '$1 != "overlay"'
}

ips() {
	for _d in /sys/class/net/*; do
		_n=${_d##*/}
		# veth: peer link (iflink != ifindex) with no DEVTYPE; vlans etc. set DEVTYPE.
		if [ "$(cat "$_d/iflink")" != "$(cat "$_d/ifindex")" ] && ! grep -q '^DEVTYPE=' "$_d/uevent"; then continue; fi
		if [ -d "$_d/bridge" ]; then case $_n in br-* | docker0) continue ;; esac; fi
		_s=$(cat "$_d/operstate")
		case $_s in up) _c=32 ;; down) _c=31 ;; *) _c=93 ;; esac
		_a=$(cat "$_d/address" 2>/dev/null)
		_ip=$(command ip -o addr show dev "$_n" 2>/dev/null | awk '
			$3 == "inet" { sub(/\/.*/, "", $4); printf "%s\033[35m%s\033[0m", sep, $4; sep = " " }
			$3 == "inet6" { sub(/\/.*/, "", $4); printf "%s\033[94m%s\033[0m", sep, $4; sep = " " }')
		printf '\033[36m%s\033[0m\t\033[%sm%s\033[0m\t%s\t%s\n' "$_n" "$_c" "$(echo "$_s" | tr a-z A-Z)" "${_a:+$(printf '\033[33m%s\033[0m' "$_a")}" "$_ip"
	done | column -t -s "$(printf '\t')"
	unset _d _n _s _c _a _ip
}
