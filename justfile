# phpelt dev tasks.

# List all recipes with their descriptions.
default:
    @just --list

# Run every gate in order: vet, lint, test, build.
check: vet lint test build

vet:
    go vet ./...

lint:
    golangci-lint run

test *arguments="./...":
    go test {{arguments}}

build:
    go build ./...

# Format every Go source in place.
fmt:
    golangci-lint fmt

# Write the types of the protocol again from its meta model.
generate:
    go generate ./protocol

# Write docs/commands.md again from the help of the commands.
reference:
    go test ./internal/cli -run '^TestReference$' -update

# Show the site of docs/ while it is edited.
site:
    cd docs && npm ci --ignore-scripts && npm run dev

# Drive the server from headless Neovim with the configuration of docs/editors.md.
smoke:
    #!/usr/bin/env bash
    set -euo pipefail
    bin="$(mktemp -d)"
    trap 'rm -rf "$bin"' EXIT
    go build -o "$bin/phpelt" .
    nvim --clean --headless -l scripts/nvim-smoke.lua "$bin/phpelt"

# Build release binaries for every supported platform into dist/, stamped with the git version.
dist version=`git describe --tags --always --dirty`:
    #!/usr/bin/env bash
    set -euo pipefail
    export CGO_ENABLED=0
    version="{{ version }}"
    rm -rf dist
    mkdir -p dist
    for target in linux/amd64 linux/arm64 darwin/arm64 windows/amd64 windows/arm64; do
        goos="${target%/*}"
        goarch="${target#*/}"
        suffix=""
        if [[ "$goos" == windows ]]; then
            suffix=".exe"
        fi
        GOOS="$goos" GOARCH="$goarch" go build -trimpath -ldflags "-s -w -X main.version=${version#v}" \
            -o "dist/phpelt-${version}-${goos}-${goarch}${suffix}" .
    done
    (cd dist && sha256sum phpelt-* >SHA256SUMS)
