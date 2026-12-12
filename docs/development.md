# Development

faehigkeiten is written in Go. The source is on
[GitHub](https://github.com/Joessst-Dev/faehigkeiten); contributions are welcome.

```sh
go run ./cmd/faehigkeiten                      # start the TUI (add CLI args to run a command)
go build ./... && go vet ./...
go run github.com/onsi/ginkgo/v2/ginkgo -r     # run the Ginkgo test suites
golangci-lint run                              # lint (config in .golangci.yml)
goreleaser release --snapshot --clean          # build all release artifacts locally
```

CI runs vet and the tests on Linux, macOS and Windows, plus golangci-lint, govulncheck and a GoReleaser
snapshot build.

## Documentation

This site is built with [VitePress](https://vitepress.dev) from the `docs/` directory and published to
GitHub Pages by the `docs` workflow on every push to `main`.

```sh
cd docs
npm ci
npm run dev       # local preview with hot reload
npm run build     # what CI runs; fails on dead links
```

Update the documentation together with any change in behaviour.

## Releases

Releases are built by GoReleaser when a `v*` tag is pushed. The workflow needs a `TAP_GITHUB_TOKEN`
secret with write access to `Joessst-Dev/homebrew-tap` and `Joessst-Dev/scoop-bucket`.
