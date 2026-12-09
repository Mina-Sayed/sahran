#!/usr/bin/env bash
set -euo pipefail
version=${1:?usage: prepare-aur.sh VERSION AUR_WORKTREE}
dest=${2:?usage: prepare-aur.sh VERSION AUR_WORKTREE}
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Invalid release version' >&2; exit 1; }
[[ -d "$dest" ]] || { echo 'Destination must exist' >&2; exit 1; }
for cmd in makepkg updpkgsums namcap; do command -v "$cmd" >/dev/null; done
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
sed "s/^pkgver=.*/pkgver=$version/" "$script_dir/PKGBUILD" > "$dest/PKGBUILD"
cd -- "$dest"
updpkgsums
if grep -Eq "['\"]SKIP['\"]" PKGBUILD; then echo 'Source checksums missing' >&2; exit 1; fi
makepkg --printsrcinfo > .SRCINFO
makepkg --cleanbuild --syncdeps
namcap PKGBUILD
while IFS= read -r package; do namcap "$package"; done < <(makepkg --packagelist)
