# Run inside the built image by osimage/common's apko-image workflow.
set -u
rc=0
for unit in tailscaled.service getty@tty1.service systemd-networkd.service \
    systemd-resolved.service systemd-timesyncd.service; do
    state=$(systemctl is-enabled "$unit" 2>&1) || { echo "FAIL: $unit: $state" >&2; rc=1; }
done
for cmd in "osimage-install --help" "bootc --version" "systemd-repart --version" \
    "tailscale version" "skopeo --version" "apk info"; do
    out=$($cmd 2>&1) || { echo "FAIL: $cmd: $out" >&2; rc=1; }
done
for cmd in lsblk sfdisk wipefs mkfs.vfat mkfs.ext4 modprobe udevadm; do
    command -v "$cmd" >/dev/null || { echo "FAIL: $cmd not found" >&2; rc=1; }
done
exit $rc
