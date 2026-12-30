#!/usr/bin/env bash
# CI and local quality checks use exactly the same tool versions.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
case "${1:-}" in
  lint)
    go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run \
      --no-config --timeout=5m --max-issues-per-linter=0 --max-same-issues=0 ./...
    ;;
  fuzz)
    for target in app:JSONInput pagination:Window stringsx:Reverse log:Config log:Namespace \
                  httpapi:Decode netx:ClientIP i18n:Negotiate schedule:Update; do
      pkg="./${target%:*}"
      name="Fuzz${target#*:}"
      # A missing target otherwise returns a successful go test exit status.
      go test -mod=readonly -list "^${name}$" "$pkg" | grep -Fx "$name"
      go test -mod=readonly -run '^$' -fuzz "^${name}$" -fuzztime="${FUZZTIME:-10s}" "$pkg"
    done
    ;;
  bench)
    go test -mod=readonly -run '^$' -bench . -benchmem -count=3 -benchtime=300ms \
      ./log ./errorsx ./metrics ./authz ./store/... ./sqlpool/... ./kafkaclient
    ;;
  evidence)
    out=${2:?specify a new directory outside the checkout}
    if [[ -n "$(git status --porcelain)" ]]; then
      echo "Commit changes before generating evidence" >&2
      exit 1
    fi
    mkdir "$out"
    git archive --format=tar.gz --prefix=gobase/ -o "$out/source.tar.gz" HEAD
    go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0 mod \
      -licenses -json -type library -output "$out/bom.cdx.json" .
    python3 -B scripts/evidence.py "$out"
    ;;
  *)
    echo "Usage: scripts/quality.sh {lint|fuzz|bench|evidence DIR}" >&2
    exit 2
    ;;
esac
