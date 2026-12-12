# Installation

faehigkeiten is a single binary, `faehigkeiten`, with the short alias `fgk`. Both are installed by
every method below.

## macOS / Linux (Homebrew)

```sh
brew install Joessst-Dev/tap/faehigkeiten
```

## Windows (Scoop)

```powershell
scoop bucket add joessst https://github.com/Joessst-Dev/scoop-bucket
scoop install faehigkeiten
```

## Linux packages

`.deb`, `.rpm` and `.apk` files are attached to every
[release](https://github.com/Joessst-Dev/faehigkeiten/releases).

## Install script (macOS / Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/Joessst-Dev/faehigkeiten/main/install.sh | sh
```

The script downloads the latest release and links `fgk` next to `faehigkeiten`.

## From source

```sh
go install github.com/Joessst-Dev/faehigkeiten/cmd/faehigkeiten@latest
```

This installs only `faehigkeiten`; create an `fgk` alias yourself if you want the short name.

## Next steps

Continue with [Getting started](./getting-started).
