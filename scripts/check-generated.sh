#!/bin/sh
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -R sqlc.yaml queries.sql migrations "$tmp/"
(cd "$tmp" && sqlc generate)
diff -ru internal/db "$tmp/internal/db"
web/node_modules/.bin/openapi-typescript openapi.json -o "$tmp/api.d.ts"
diff -u web/src/api.d.ts "$tmp/api.d.ts"
