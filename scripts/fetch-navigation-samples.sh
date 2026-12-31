#!/bin/bash
# Opt-in only. Check out pinned test inputs without building their projects.
set -euo pipefail
dest="${1:?pass a new directory for the sample repositories}"
mkdir "$dest"
cd "$dest"
while read -r repo revision; do
  dir="${repo##*/}"
  git init --quiet "$dir"
  git -C "$dir" fetch --quiet --depth=1 "https://github.com/$repo.git" "$revision"
  git -C "$dir" checkout --quiet --detach FETCH_HEAD
  echo "$dir $revision"
done <<'SAMPLES'
preactjs/preact c3867676f183b86c6e7f5cf29ba3ca8a3a9d34d5
pallets/flask 49943b5a94413a530761350f04e896f76e8d620e
DaveGamble/cJSON 6d9f2443ab071f86e5d9b43025a40929ec41c46c
fmtlib/fmt 9c5558403cd34cd812b3add6416bd9faec6f6fb6
BurntSushi/ripgrep 496a9db8afade4e21334133af92fabff15f7cf4e
DapperLib/Dapper a0407f36ec3feaeee5619b8aab4db7407646618e
Seldaek/monolog b68d165f6e9fe355967ea5d59da48cb0985b25bd
bats-core/bats-core 76427d91811320feb57b36edb6107ef6791af692
SAMPLES
