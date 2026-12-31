#!/bin/bash
# Publish a verified service binary for the current user.
set -euo pipefail
# The packaged installer also runs without Node.js or a checkout.
# Keep the arguments in en, zh, es, pt, ja, de order.
install_message() {
  case "${LC_ALL:-${LC_MESSAGES:-${LANG:-en}}}" in
    zh*) printf '%s\n' "$2" ;;
    es*) printf '%s\n' "$3" ;;
    pt*) printf '%s\n' "$4" ;;
    ja*) printf '%s\n' "$5" ;;
    de*) printf '%s\n' "$6" ;;
    *)   printf '%s\n' "$1" ;;
  esac
}

src="${1:?expected a directory with one-lsp and THIRD_PARTY_NOTICES.txt}"
dest="$HOME/.local/share/one-lsp"
umask 077
mkdir -p "$dest"
if [ -d "$dest/one-lsp" ]; then
  echo "Expected an executable at $dest/one-lsp, found a directory" >&2
  exit 1
fi
tmp="$(mktemp -d "$dest/install.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
runtime="$src/one-lsp"
if [ -f "$src/bin/one-lsp" ]; then runtime="$src/bin/one-lsp"; fi
cp "$runtime" "$src/THIRD_PARTY_NOTICES.txt" "$tmp/"
chmod 755 "$tmp/one-lsp"
"$tmp/one-lsp" --self-test
if [ "${2:-}" = --if-missing ]; then
  # Use a hard link on the destination volume: two simultaneous windows
  # cannot overwrite each other or replace a separately managed service.
  if ln "$tmp/one-lsp" "$dest/one-lsp" 2>/dev/null; then
    mv -f "$tmp/THIRD_PARTY_NOTICES.txt" "$dest/"
  elif [ ! -x "$dest/one-lsp" ] || [ ! -f "$dest/one-lsp" ]; then
    echo "Cannot install $dest/one-lsp" >&2
    exit 1
  fi
  exit 0
fi
# Publish on the same volume. Keep the previous executable until the
# replacement service acknowledges startup on its control socket.
if [ -f "$dest/one-lsp" ]; then ln "$dest/one-lsp" "$tmp/previous"; fi
mv -f "$tmp/one-lsp" "$dest/one-lsp"
if ! "$dest/one-lsp" service upgrade; then
  if [ -f "$tmp/previous" ]; then
    mv -f "$tmp/previous" "$dest/one-lsp"
    "$dest/one-lsp" service ensure || true
    install_message 'Upgrade failed. Restored the previous server.' 'One LSP 更新失败，已恢复原程序。' \
      'Falló la actualización. Se restauró la versión anterior.' 'Falha na atualização. A versão anterior foi restaurada.' \
      '更新に失敗したため、以前のバージョンに戻しました。' 'Update fehlgeschlagen. Die vorherige Version wurde wiederhergestellt.' >&2
  fi
  exit 1
fi
mv -f "$tmp/THIRD_PARTY_NOTICES.txt" "$dest/"
install_message "Installed $dest/one-lsp" "已安装 $dest/one-lsp" \
  "Instalado en $dest/one-lsp" "Instalado em $dest/one-lsp" \
  "$dest/one-lsp をインストールしました。" "Installiert unter $dest/one-lsp"
