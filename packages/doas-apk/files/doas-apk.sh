case $- in *i*) ;; *) return 0 ;; esac

# Full path required: doas matches the rule's cmd literally.
[ "$(id -u)" -eq 0 ] || alias apk='doas /sbin/apk'
