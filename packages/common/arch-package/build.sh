#!/bin/bash
# Repackages dist/$APK_ARCH/$TARGET-*.apk as an Arch package in dist/arch.
# Env: TARGET, BINARY (defaults to TARGET), DEPENDS, FILES (further apk paths
# to install as they are), APK_ARCH (defaults to this machine's). Runs as root and needs a nonroot user.
set -euo pipefail
export APK_ARCH=${APK_ARCH:-$(uname -m)}
case $APK_ARCH in
x86_64) machine=X86-64 ;;
aarch64) machine=AArch64 ;;
*) echo "Unsupported architecture: $APK_ARCH" >&2; exit 1 ;;
esac
export machine
set -- dist/"$APK_ARCH"/"$TARGET"-[0-9]*-r[0-9]*.apk
if [[ $# -ne 1 || ! -f $1 ]]; then
  echo "Expected one $APK_ARCH APK for $TARGET, found: $*" >&2
  exit 1
fi
work=$(mktemp -d)
cp "$1" "$work/input.apk"
APK_SHA256=$(sha256sum "$1" | cut -d' ' -f1)
export APK_SHA256
chown -R nonroot:nonroot "$work"
# makepkg refuses to run as root.
cat > "$work/build.sh" <<'BUILD'
set -euo pipefail
cd "${0%/*}"
[[ $TARGET =~ ^[a-z0-9_+][a-z0-9_.+-]*$ ]] || { echo "Invalid package: $TARGET" >&2; exit 1; }
BINARY=${BINARY:-$TARGET}
[[ $BINARY =~ ^[a-zA-Z0-9_+][a-zA-Z0-9_.+-]*$ ]] || { echo "Invalid binary: $BINARY" >&2; exit 1; }
read -ra depends <<<"$DEPENDS"
for dep in "${depends[@]}"; do
  [[ $dep =~ ^[a-z0-9@_+][a-z0-9@._+-]*([\<\>]?=?[a-zA-Z0-9:._+-]+)?$ ]] || { echo "Invalid dependency: $dep" >&2; exit 1; }
done
read -ra files <<<"${FILES:-}"
for f in "${files[@]}"; do
  [[ $f =~ ^[A-Za-z0-9_+-][A-Za-z0-9_.+/-]*$ && /$f/ != */../* ]] || { echo "Invalid file: $f" >&2; exit 1; }
done
{
  printf '_target=%q\n_binary=%q\n_machine=%q\narch=(%q)\n' "$TARGET" "$BINARY" "$machine" "$APK_ARCH"
  printf 'depends=('; (( ${#depends[@]} == 0 )) || printf '%q ' "${depends[@]}"; printf ')\n'
  printf '_files=('; (( ${#files[@]} == 0 )) || printf '%q ' "${files[@]}"; printf ')\n'
  printf 'sha256sums=(%q)\n' "$APK_SHA256"
} > PKGBUILD
cat >> PKGBUILD <<'PKG'
_meta=$(bsdtar -xOf "$startdir/input.apk" .PKGINFO) || exit 1
_field() { sed -n "s/^$1 = //p" <<<"$_meta"; }
pkgname=$(_field pkgname)
_version=$(_field pkgver)
if [[ $pkgname != "$_target" || $(_field arch) != "${arch[0]}" || ! $_version =~ ^([a-zA-Z0-9_+.]+)-r([0-9]+)$ ]]; then
  echo "Unsupported APK: $pkgname $_version" >&2
  exit 1
fi
pkgver=${BASH_REMATCH[1]}
pkgrel=$((10#${BASH_REMATCH[2]} + 1))
pkgdesc=$(_field pkgdesc)
url=$(_field url)
license=("$(_field license)")
options=('!strip' '!debug')
source=(input.apk)
noextract=(input.apk)
# Config files that osimage/live replaced with links into /run.
mapfile -t backup < <(bsdtar -tvf "$startdir/input.apk" |
  sed -n "s|^l.* \(etc/[^ ]*\) -> /run/osimage-upgrade/$pkgname/dir/[^/]*$|\1|p")

package() {
  local root="$srcdir/apk" live="$srcdir/apk/usr/libexec/$pkgname" exe file
  mkdir -p "$root"
  bsdtar -xf "$srcdir/input.apk" -C "$root"
  exe="$root/usr/bin/$_binary"
  # osimage/live leaves a launcher script in usr/bin.
  if [[ -f $live/$_binary ]]; then exe="$live/$_binary"; fi
  export LC_ALL=C
  readelf -hW "$exe" > header || return 1
  grep -q "Machine:.*$_machine" header || return 1
  readelf -lW "$exe" > segments || return 1
  readelf -dW "$exe" > dynamic || return 1
  if grep -q INTERP segments || grep -q NEEDED dynamic; then
    echo "Dynamic binary needs an Arch dependency review" >&2
    return 1
  fi
  install -Dm755 "$exe" "$pkgdir/usr/bin/$_binary"
  for file in "${backup[@]}"; do
    install -Dm"$(stat -c %a "$live/${file##*/}")" "$live/${file##*/}" "$pkgdir/$file"
  done
  # Drop-ins and enablement links are left to the Arch host.
  for file in "$root"/usr/lib/systemd/system/*.{service,socket,timer}; do
    if [[ -f $file && ! -L $file ]]; then
      install -Dm644 "$file" "$pkgdir/usr/lib/systemd/system/${file##*/}"
    fi
  done
  for file in "${_files[@]}"; do
    if [[ ! -f $root/$file || -L $root/$file ]]; then
      echo "$file is not a regular file in the apk" >&2
      return 1
    fi
    install -Dm"$(stat -c %a "$root/$file")" "$root/$file" "$pkgdir/$file"
  done
  if [[ -d $root/usr/share/licenses/$pkgname ]]; then
    install -Dm644 -t "$pkgdir/usr/share/licenses/$pkgname" "$root/usr/share/licenses/$pkgname"/*
  fi
}
PKG
# The dependencies are only needed at run time.
CARCH=$APK_ARCH PKGEXT=.pkg.tar.zst makepkg --cleanbuild --nodeps --noconfirm
cat PKGBUILD
mkdir db
pacman --dbpath db -Qip ./*.pkg.tar.zst
pacman --dbpath db -Qlp ./*.pkg.tar.zst
BUILD
su -s /bin/bash nonroot "$work/build.sh"
mkdir -p dist/arch
cp "$work"/*.pkg.tar.zst dist/arch/
