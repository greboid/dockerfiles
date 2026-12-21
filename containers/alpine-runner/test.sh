# Run inside the built image by containers/common's workflows.
rc=0
for cmd in "apk info" "apko version" "melange version" "buildah --version" "id -un" \
    "bwrap --version" "git --version" "curl --version" "go version"; do
    out=$($cmd 2>&1) || { echo "FAIL: $cmd: $out" >&2; rc=1; }
done
for cmd in apko-publish melange-build gofmt bash fakeroot makepkg pacman zstd \
    action-apk-publish action-apko-changelog action-docker-build action-docker-login \
    action-docker-push action-generic-publish action-git-checkout action-git-commit \
    action-git-try-push action-go-build action-go-lint action-go-setup action-go-test \
    action-go-vet action-node-setup action-oidc-token action-package-latest action-release; do
    command -v "$cmd" >/dev/null || { echo "FAIL: $cmd not found" >&2; rc=1; }
done
exit $rc
