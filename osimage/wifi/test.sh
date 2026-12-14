# Run inside the built image by osimage/common's apko-image workflow.
set -u
rc=0
for unit in docker.service docker.socket tailscaled.service drover.service \
    vector-journald.service systemd-networkd.service systemd-resolved.service iwd.service; do
    state=$(systemctl is-enabled "$unit" 2>&1) || { echo "FAIL: $unit: $state" >&2; rc=1; }
done
dockerd --validate --config-file /usr/libexec/docker-engine/daemon.json ||
    { echo 'FAIL: docker daemon.json' >&2; rc=1; }
exit $rc
