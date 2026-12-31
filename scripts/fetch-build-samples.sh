#!/bin/bash
# Only fetch pinned Git objects. Never run a sampled build here.
set -euo pipefail
dest="${1:?pass a new directory for the build navigation samples}"
mkdir "$dest"
dest=$(cd "$dest" && pwd)
cd "$(dirname "$0")/.."
# Keep the manifest in one place for the fetcher and the offline test runner.
node -e 'for (const [repo,rev] of Object.entries(require("./integration/test/build-projects.json"))) console.log(repo,rev)' |
while read -r repo rev; do
  dir="$dest/${repo##*/}"
  git init --quiet "$dir"
  git -C "$dir" -c http.lowSpeedTime=90 -c http.lowSpeedLimit=100 fetch --quiet --depth=1 "https://github.com/$repo.git" "$rev"
  git -C "$dir" checkout --quiet --detach "$rev"
  echo "$repo $rev"
done
