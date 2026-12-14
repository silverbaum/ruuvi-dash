default:
    @just --list

install:
    npm --prefix web ci
    go mod download
    cd web && npx playwright install chromium --only-shell

generate:
    sqlc generate
    npm --prefix web run types

check:
    test -z "$(gofmt -l *.go internal)"
    go vet ./...
    npm --prefix web run check

test:
    go test ./...
    npm --prefix web test

build:
    npm --prefix web run build
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ruuvi .

run: build
    bin/ruuvi

e2e: build
    npm --prefix web run e2e

smoke:
    sh scripts/smoke.sh

generated:
    sh scripts/check-generated.sh

race:
    CGO_ENABLED=1 go test -race ./...

verify: generated check test race e2e smoke

# Two billable Responses requests (preset overview, historical custom question) with anonymous summaries from a v2 backup.
analysis-live $RUUVIDASH_ANALYSIS_BACKUP:
    node scripts/analysis-live.mjs
