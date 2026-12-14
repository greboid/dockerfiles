# Run inside the built image by containers/common's workflows.
rc=0
for cmd in "apk info" "apko version" "melange version" "buildah --version" \
    "bwrap --version" "git --version" "curl --version"; do
    out=$($cmd 2>&1) || { echo "FAIL: $cmd: $out" >&2; rc=1; }
done
for cmd in apko-publish melange-build; do
    command -v "$cmd" >/dev/null || { echo "FAIL: $cmd not found" >&2; rc=1; }
done
exit $rc
