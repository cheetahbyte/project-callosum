# Private Homebrew install

The tap and GitHub Releases both live in `cheetahbyte/project-callosum`. The
`callosum` cask installs `Callosum.app` and links its bundled `callosum` CLI
into Homebrew's `bin`. The review helper stays inside the app. No separate
CLI formula or source build is needed. The cask is available once a release
and its generated `Casks/callosum.rb` have landed.

## Install or upgrade

Use Apple Silicon, macOS 27 or later, and Homebrew 7.0.17 or later. Git and
release downloads authenticate separately:

1. Configure an SSH key that can clone the private repository, then tap it:

   ```sh
   brew tap cheetahbyte/project-callosum git@github.com:cheetahbyte/project-callosum.git
   brew trust --cask cheetahbyte/project-callosum/callosum
   ```

2. Use a GitHub token with read access to repository contents (for a
   fine-grained PAT, select only `project-callosum` and grant **Contents: Read**).
   If `gh` is already authenticated with such a credential, in a POSIX shell:

   ```sh
   token=$(gh auth token --hostname github.com) && [ -n "$token" ] &&
     HOMEBREW_CALLOSUM_TOKEN="$token" brew install --cask cheetahbyte/project-callosum/callosum
   unset token
   ```

   Otherwise, supply the token from your secret manager as
   `HOMEBREW_CALLOSUM_TOKEN` for that command. Do not put it in the tap URL,
   the cask, or shell history. Keep shell tracing off. Homebrew defers the
   token until download time and does not forward the authorization header
   to the release asset's redirect destination.

3. Run `callosum --help` and open `/Applications/Callosum.app`. If `callosum`
   resolves to an older standalone install, check `command -v callosum` and
   your `PATH`. If an existing `Callosum.app` conflicts, quit it and move it
   out of the Applications directory before installing. The current build is
   ad-hoc signed, not Developer ID signed or notarized. macOS may block the
   downloaded app; use the [source install](../apps/desktop-old/README.md) if
   you cannot approve it using your Mac's normal security settings.

To upgrade, quit Callosum, run `brew update`, and repeat the authenticated
command with `upgrade --cask` instead of `install --cask`. To remove the app
and CLI link, run `brew uninstall --cask cheetahbyte/project-callosum/callosum`.
A private asset may return 404 when the token is missing, expired, or lacks
access. If access is correct, check that the cask points to an asset on the
published release, not to an asset that was deleted and replaced. A checksum
mismatch is a release error; do not disable checksum verification.

## Prepare a release in CI

From the release checkout, on an arm64 macOS runner with the macOS 27 SDK and
[desktop build prerequisites](../apps/desktop-old/README.md), run:

```sh
set -eu
: "${RELEASE_TAG:?set RELEASE_TAG to the checked-out tag vX.Y.Z}"
mkdir -p dist
./scripts/build-desktop.sh
archive=$(./scripts/homebrew-release.sh package "$RELEASE_TAG" \
  apps/desktop-old/.build/Callosum.app dist)
```

This produces one `Callosum-X.Y.Z-arm64.zip` without overwriting an existing
archive. The script checks the bundle and its three executable architectures
before packaging. Prerelease tags are not supported.

Your release job uploads **that exact ZIP** to a GitHub Release in
`cheetahbyte/project-callosum` and supplies the resulting numeric asset ID
(`id` in the GitHub REST upload response, not the release ID). Use the same
archive after upload to render the cask:

```sh
: "${ASSET_ID:?set ASSET_ID to the uploaded asset ID}"
./scripts/homebrew-release.sh cask "$RELEASE_TAG" "$ASSET_ID" "$archive" \
  > dist/callosum.rb
ruby -c dist/callosum.rb
```

The job should land the generated file as `Casks/callosum.rb` on the tap's
default branch only once the release is available to read-only credentials.
The script does not call GitHub, create releases, edit the tracked cask, or
commit anything. Keep the published asset immutable; release a new version
instead of replacing its bytes or asset ID. The cask uses the GitHub asset
API with `Accept: application/octet-stream`, and Homebrew checks the ZIP's
SHA-256 before installation.

Run the focused checks without GitHub credentials:

```sh
./scripts/homebrew-release-test.sh
# Also verify archive extraction and run the bundled CLI on the release runner:
./scripts/homebrew-release-test.sh apps/desktop-old/.build/Callosum.app
```
