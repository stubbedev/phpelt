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
