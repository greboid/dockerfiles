# pi-host

Everything the Raspberry Pi host needs on top of Alpine: its package list, the
config shared with the osimage images, and the few files only it uses.
`/etc/apk/world` holds just `pi-host`. It runs systemd, and has no sshd: login
is Tailscale SSH or the console.

`/etc/apk/protected_paths.d/pi-host.list` makes apk replace local edits under
the listed paths with the packaged config, without leaving `.apk-new` files.

## Install

Install Alpine 3.25 (aarch64) to disk with `setup-alpine`. Set the hostname and
a root password, and do not create a user: the package creates `greboid` with
UID 1001. Then run everything below as root on the console.

Join the tailnet, as the package repository is only reachable from there:

```sh
cat > /etc/apk/repositories <<EOF
https://dl-cdn.alpinelinux.org/alpine/v3.25/main
https://dl-cdn.alpinelinux.org/alpine/v3.25/community
EOF
apk update
apk add tailscale tailscale-openrc
rc-service tailscale start
tailscale up --ssh
```

Replace the installed packages, including OpenRC, with `pi-host`:

```sh
repo=https://git.mouse-lake.ts.net/api/packages/packages/alpine
wget -O /etc/apk/keys/packages@f3acd02d7d98309c4ae1d1bf92e58fe2673383ee9b816cb8b0ef8a5eac56c6bc.rsa.pub $repo/key
echo $repo/v3.25/main >> /etc/apk/repositories
echo pi-host > /etc/apk/world
apk update
apk upgrade
```

`/boot/cmdline.txt` must now have `init=/usr/lib/systemd/systemd` and
`cgroup_enable=memory`, or the host will not boot properly. The original is in
`cmdline.txt.bak`.

```sh
cat /boot/cmdline.txt
sync
reboot -f
```

The first boot also creates the host's key for stack secrets.

## Check

```sh
systemctl --failed
networkctl status end0
tailscale status
runcage key list
drover node
```
