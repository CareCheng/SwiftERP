#!/usr/bin/env bash
set -euo pipefail

platform="$1"
destination="$2"
cross_compile="${SWIFTERP_SERVER_CROSS_COMPILE:-false}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export CGO_ENABLED=0
if [[ "$cross_compile" == true ]]; then
  export GOOS=darwin GOARCH=arm64
fi
exe=""
[[ "$platform" != windows-* ]] || exe=".exe"
link="-X swifterp/internal/release.Version=$GITHUB_REF_NAME"
if [[ -n "${SWIFTERP_SERVER_UPDATE_PUBLIC_KEY:-}" ]]; then
  link+=" -X swifterp/internal/release.PublicKey=$SWIFTERP_SERVER_UPDATE_PUBLIC_KEY"
fi
mkdir -p "$destination" "$work/package/licenses/go"
go build -mod=readonly -trimpath -ldflags "$link" -o "$work/package/swifterp$exe" ./cmd/swifterp
go build -mod=readonly -trimpath -ldflags "$link" -o "$work/package/swifterp-launcher$exe" ./cmd/swifterp-launcher
cp "$GITHUB_WORKSPACE/LICENSE" "$work/package/"
cp web/dist/THIRD-PARTY-WEB.md "$work/package/"
cp "$(go env GOROOT)/LICENSE" "$work/package/licenses/go/Go-LICENSE"
shopt -s nullglob
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' ./cmd/swifterp ./cmd/swifterp-launcher |
  sort -u | while read -r module directory; do
    [[ -n "$module" ]] || continue
    target="$work/package/licenses/go/$module"
    mkdir -p "$target"
    for notice in "$directory"/{LICENSE,LICENCE,COPYING,NOTICE,PATENTS}*; do
      if [[ -f "$notice" ]]; then cp "$notice" "$target/"; fi
    done
  done
(
  cd "$work"
  ./package/swifterp-launcher"$exe" -state "$PWD/state" -- -listen 127.0.0.1:18080 \
    -origin http://127.0.0.1:18080 -dev-http > server.log 2>&1 &
  pid=$!
  trap 'kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true' EXIT
  if [[ "$cross_compile" == true ]]; then
    exit 0
  fi
  if ! curl -fsS --retry 15 --retry-delay 1 --retry-connrefused \
    http://127.0.0.1:18080/api/v1/health > health.json; then
    cat server.log
    exit 1
  fi
  node --input-type=module -e '
    import {readFileSync} from "node:fs";
    const {service, apiVersion, version} = JSON.parse(readFileSync("health.json", "utf8"));
    if (service !== "SwiftERP" || apiVersion !== 1 || version !== process.env.GITHUB_REF_NAME) process.exit(1);
  '
  curl -fsS http://127.0.0.1:18080/ > index.html
  grep -Fq '<title>SwiftERP</title>' index.html
)
tar -czf "$destination/SwiftERP-server-$platform.tar.gz" -C "$work/package" .
