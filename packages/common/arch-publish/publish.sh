#!/bin/bash
# Publishes the package in dist/arch to the owner's os Arch repository.
# Env: TARGET, APK_ARCH (defaults to this machine's), GITHUB_SERVER_URL,
# GITHUB_REPOSITORY, and TOKEN or USERNAME and PASSWORD.
set -euo pipefail
arch=${APK_ARCH:-$(uname -m)}
cd dist/arch
files=(*.pkg.tar.zst)
[[ ${#files[@]} == 1 && -f ${files[0]} ]]
file=${files[0]}
version=${file#"$TARGET-"}
version=${version%-"$arch".pkg.tar.zst}

response=$(mktemp)
# Keeps the credentials out of the process list.
auth() {
  if [[ -n ${TOKEN:-} ]]; then
    printf 'header = "Authorization: Bearer %s"\n' "$TOKEN"
  else
    printf 'user = "%s:%s"\n' "${USERNAME:?}" "${PASSWORD:?}"
  fi
}
request() { auth | curl -sS -K - -o "$response" -w '%{http_code}' "$@"; }
fail() { echo "$1: HTTP $2" >&2; cat "$response" >&2; exit 1; }

owner=${GITHUB_REPOSITORY%%/*}
repo="$GITHUB_SERVER_URL/api/packages/$owner/arch/os"
status=$(request --upload-file "$file" "$repo")
if [[ $status == 409 ]]; then
  echo "Replacing $file"
  status=$(request -X DELETE "$repo/$TARGET/$version/$arch")
  [[ $status == 204 ]] || fail "Deleting the old package" "$status"
  status=$(request --upload-file "$file" "$repo")
fi
[[ $status == 201 ]] || fail "Upload" "$status"

# 400 means the package is already linked.
status=$(request -X POST "$GITHUB_SERVER_URL/api/v1/packages/$owner/arch/$TARGET/-/link/${GITHUB_REPOSITORY#*/}")
[[ $status == 201 || $status == 400 ]] || fail "Linking" "$status"

auth | curl -fsS -K - "$repo/$arch/$file" | cmp - "$file"
echo "Published $file"
