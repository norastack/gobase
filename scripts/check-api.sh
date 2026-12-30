#!/usr/bin/env bash
# Compare the working tree to a trusted, locally available base commit.
set -euo pipefail
export GOWORK=off
base=$(git rev-parse --verify "${1:?base commit required}^{commit}")
if ! git cat-file -e "$base:go.mod" 2>/dev/null; then
    echo "Base has no Go module. This is the initial API."
    exit 0
fi
scratch=$(mktemp -d)
trap 'python3 -c "import shutil,sys; shutil.rmtree(sys.argv[1])" "$scratch"' EXIT
git archive "$base" | tar -xf - -C "$scratch"
module=$(go list -m)
(cd "$scratch" && apidiff -m -w "$scratch/old.api" "$module")
apidiff -m -w "$scratch/new.api" "$module"
apidiff -m "$scratch/old.api" "$scratch/new.api"
# apidiff prints incompatibilities but does not set a failing exit status.
apidiff -m -incompatible "$scratch/old.api" "$scratch/new.api" > "$scratch/breaks"
test ! -s "$scratch/breaks"
