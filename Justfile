set positional-arguments

default:
    @just --list

list:
    @just --list

fmt-check:
    @test -z "$(gofmt -l ./cmd ./internal ./scripts)"

vet:
    go vet ./...

test:
    CGO_ENABLED=1 go test -count=1 ./...

build:
    mkdir -p dist
    CGO_ENABLED=1 go build -o dist/agentwiki ./cmd/agentwiki

container-build image="agentwiki:dev":
    docker build -t "$1" .

container-smoke image="agentwiki:dev":
    scripts/container-smoke.sh "$1"

install:
    CGO_ENABLED=1 go install ./cmd/agentwiki

run *args:
    CGO_ENABLED=1 go run -buildvcs=true ./cmd/agentwiki "$@"

check: fmt-check vet test build
