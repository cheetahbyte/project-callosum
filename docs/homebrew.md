# Install with Homebrew

This repository is its own Homebrew tap. Both formulae install released programs for Apple Silicon and Linux. `callosum` includes the web page for `callosum web open`. Intel Macs have no package and need `--HEAD`.

Add the tap. The name must be `cheetahbyte/callosum`, and the URL is required because the repository is not called `homebrew-callosum`:

```sh
brew tap cheetahbyte/callosum https://github.com/cheetahbyte/project-callosum.git
```

## Axon TUI with its runtime

```sh
brew trust --formula cheetahbyte/callosum/callosum cheetahbyte/callosum/axon
brew install cheetahbyte/callosum/axon
```

This installs `axon` and, as a dependency, `callosum`. Trust both: Homebrew does not extend trust to dependencies and otherwise refuses to load the runtime formula.

## Runtime only

```sh
brew trust --formula cheetahbyte/callosum/callosum
brew install cheetahbyte/callosum/callosum
```

Installing does not start a service. [Connect Soma](../README.md#quick-start) before the first prompt.

## Check which copy runs

```sh
type -a axon callosum
```

Axon TUI starts the first `callosum` on PATH. A copy in `~/.local/bin` or `~/go/bin` can hide the Homebrew one. Remove the old copy or put `$(brew --prefix)/bin` first.

## Update

```sh
brew update
brew upgrade
```

Axon TUI no longer self-updates. Use Homebrew to update both binaries. A running host can keep using the old runtime until it is restarted.

## Latest `main`

`--HEAD` builds the latest commit from source and installs Go and Bun for it. Homebrew keeps such a copy on `main`, so switch by reinstalling:

```sh
brew uninstall cheetahbyte/callosum/axon cheetahbyte/callosum/callosum
brew install cheetahbyte/callosum/axon
```

Add `--HEAD` to the install command to go back to `main`. For the runtime too, install `callosum` with `--HEAD` first. Update these copies with `brew upgrade --fetch-HEAD` and both names.

## Publish a release

1. Set the version in `version.go` and merge it.
2. Push the matching tag, such as `v0.3.0`.
3. The release workflow builds the programs, installs them with Homebrew on macOS and Linux, publishes the release and pushes a `formula-…` branch.
4. Merge that branch. Homebrew offers the version from then on. The workflow opens the pull request itself if the repository allows GitHub Actions to do so, and otherwise links to it in its summary.

Edit the formulae in `packaging/homebrew/`. The workflow writes the files in `Formula/`.

## Remove

```sh
brew uninstall cheetahbyte/callosum/axon cheetahbyte/callosum/callosum
brew untrust --formula cheetahbyte/callosum/axon cheetahbyte/callosum/callosum
brew untap cheetahbyte/callosum
```

Conversations and settings in `~/.callosum` are kept.
