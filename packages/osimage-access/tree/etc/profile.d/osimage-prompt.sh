case $- in *i*) ;; *) return 0 ;; esac

# ash decodes prompt escapes after command substitution, bash before it.
# __osimage_n changes only when a command ran, not on an empty line.
if [ -n "${BASH_VERSION:-}" ]; then
	__osimage_so='\001\033[' __osimage_sc='m\002' __osimage_n='\#'
else
	__osimage_so='\\[\\e[' __osimage_sc='m\\]' __osimage_n='$LINENO'
fi

__osimage_ps1() {
	_s=$1
	[ "$2" = "$3" ] && _s=0
	_b=$(git symbolic-ref --short -q HEAD 2>/dev/null || git rev-parse --short HEAD 2>/dev/null) && printf " ${__osimage_so}33${__osimage_sc}⎇%s${__osimage_so}0${__osimage_sc}" "$_b"
	if [ "$_s" -eq 0 ]; then _s=32; else _s=31; fi
	printf "${__osimage_so}${_s}${__osimage_sc}"
}

if [ "$(id -u)" -eq 0 ]; then _c=31; else _c=32; fi
PS1='\[\e['$_c'm\]\u@\h\[\e[0m\] \[\e[34m\]\w\[\e[0m\]$(__osimage_ps1 $? '$__osimage_n' ${__osimage_line:-})❯\[\e[$(( (__osimage_line='$__osimage_n')*0 ))m\] '
unset _c __osimage_n
