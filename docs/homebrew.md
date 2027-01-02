# Install with Homebrew

This repository is its own Homebrew tap. There is no packaged release yet, so both formulae build the latest `main` from source and need `--HEAD`. Homebrew installs Go and Bun for the build, which also includes the web page for `callosum web open`.

Add the tap. The name must be `cheetahbyte/callosum`, and the URL is required because the repository is not called `homebrew-callosum`:

```sh
brew tap cheetahbyte/callosum https://github.com/cheetahbyte/project-callosum.git
```

## Axon TUI with its runtime

```sh
brew trust --formula cheetahbyte/callosum/callosum cheetahbyte/callosum/axon
brew install --HEAD cheetahbyte/callosum/axon
```

This installs `axon` and, as a dependency, `callosum`. Trust both: Homebrew does not extend trust to dependencies and otherwise refuses to load the runtime formula.

## Runtime only

```sh
brew trust --formula cheetahbyte/callosum/callosum
brew install --HEAD cheetahbyte/callosum/callosum
```

Installing does not start a service. [Connect Soma](../README.md#quick-start) before the first prompt.

## Check which copy runs

```sh
type -a axon callosum
```

Axon TUI starts the first `callosum` on PATH. A copy in `~/.local/bin` or `~/go/bin` can hide the Homebrew one. Remove the old copy or put `$(brew --prefix)/bin` first.

## Update

Name both formulae. A plain `brew upgrade` does not check `main` for new commits, and updating `axon` alone does not update an installed `callosum`:

```sh
brew update
brew upgrade --fetch-HEAD cheetahbyte/callosum/callosum cheetahbyte/callosum/axon
```

Axon TUI no longer self-updates. Use Homebrew to update both binaries. A running host can keep using the old runtime until it is restarted.

## Remove

```sh
brew uninstall cheetahbyte/callosum/axon cheetahbyte/callosum/callosum
brew untrust --formula cheetahbyte/callosum/axon cheetahbyte/callosum/callosum
brew untap cheetahbyte/callosum
```

Conversations and settings in `~/.callosum` are kept.
