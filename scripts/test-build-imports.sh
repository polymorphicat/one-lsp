#!/bin/bash
# Explicit native import is for trusted sample revisions only. Build isolated
# local clones, never the user's checkout. Maven and Gradle must be primed.
set -euo pipefail
samples=$(cd "${1:?pass the directory created by fetch-build-samples.sh}" && pwd)
: "${LSP_BINARY:?run via scripts/test-languages.sh}"
cd "$(dirname "$0")/.."
work=$(mktemp -d "${TMPDIR:-/tmp}/one-builds.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export ONE_LSP_CACHE="$work/cache" ONE_LSP_INDEX_CACHE="$work/index" ANDROID_USER_HOME="$work/android"
mkdir "$ANDROID_USER_HOME"
for project in spring-petclinic spring-petclinic-kotlin gson okio; do
  src="$samples/$project"
  rev=$(node -e 'const rows = Object.entries(require("./integration/test/build-projects.json"));console.log(rows.find(([repo]) => repo.endsWith("/" + process.argv[1]))[1])' "$project")
  test "$(git -C "$src" rev-parse HEAD)" = "$rev" || { echo "Unexpected revision for $project" >&2; exit 1; }
  git clone --quiet --no-checkout --no-hardlinks "$src" "$work/$project"
  git -C "$work/$project" checkout --quiet --detach "$rev"
  case "$project" in
    gson) args=(-o compile -DskipTests -Dcheckstyle.skip=true -Dspotless.check.skip=true) ;;
    spring-petclinic) args=(-o) ;;
    *) args=(--offline --no-daemon --max-workers=2) ;;
  esac
  "$LSP_BINARY" import "$work/$project" "${args[@]}"
  PROJECT="$project" CHECK_IMPORT=1 ONE_LSP_TEST_INDEX_MODE=onDemand node integration/test/projects.js "$work"
done
