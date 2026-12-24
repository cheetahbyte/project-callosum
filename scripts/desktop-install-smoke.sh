#!/bin/bash
# Exercise the installer against an existing signed build, never /Applications.
set -euo pipefail
cd "$(dirname "$0")/.."
source_app="$PWD/apps/desktop-old/.build/Callosum.app"
/usr/bin/codesign --verify --deep --strict "$source_app"
scratch=$(mktemp -d "$PWD/apps/desktop-old/.build/install-test.XXXXXXXX")
trap 'rm -rf "$scratch"' EXIT
mkdir -p "$scratch/scripts" "$scratch/apps/desktop-old/.build" "$scratch/Test Applications"
cp scripts/{install-desktop,desktop-bundle}.sh "$scratch/scripts/"
/usr/bin/ditto "$source_app" "$scratch/apps/desktop-old/.build/Callosum.app"
cat > "$scratch/scripts/build-desktop.sh" <<'BUILD'
#!/bin/bash
set -eu
[[ ${FAIL_BUILD:-} != yes ]]
BUILD
chmod +x "$scratch/scripts/build-desktop.sh"
cd "$scratch"
app="$scratch/Test Applications/Callosum.app"
install_app() { scripts/install-desktop.sh "$scratch/Test Applications"; }
install_app
/usr/bin/codesign --verify --strict --deep "$app"
# Both older signed layouts are safe to upgrade.
legacy="$app/Contents/MacOS/callosum-computer"
for version in 2 3; do
    rm "$legacy"
    if [[ $version == 3 ]]; then
        cp "$app/Contents/MacOS/callosum" "$legacy"
    fi
    printf '%s\n' "project-callosum local desktop package v$version" > "$app/Contents/Resources/callosum-local-package"
    /usr/bin/codesign --force --sign - --timestamp=none "$app"
    first=$(stat -f %i "$app")
    install_app
    [[ $(stat -f %i "$app") != "$first" && -L "$legacy" && $(readlink "$legacy") == callosum ]]
done
install_app
/usr/bin/codesign --verify --strict --deep "$app"
current=$(stat -f %i "$app")
if FAIL_BUILD=yes install_app; then exit 1; fi
printf 'tampered' >> apps/desktop-old/.build/Callosum.app/Contents/MacOS/callosum
if install_app; then exit 1; fi
[[ $(stat -f %i "$app") == "$current" ]]
/usr/bin/codesign --verify --strict --deep "$app"
/usr/bin/ditto "$app" apps/desktop-old/.build/Callosum.app
mv "$app" original.app
ln -s "$scratch/original.app" "$app"
if install_app; then exit 1; fi
[[ -L $app ]]
unlink "$app"
mkdir "$app"
touch "$app/keep"
if install_app; then exit 1; fi
[[ -f $app/keep ]]
echo 'Desktop install checks passed.'
