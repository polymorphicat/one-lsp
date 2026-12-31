#!/bin/bash
# Install the platform core before optional local language VSIXs.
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

server_only=false
if [ "${1:-}" = --server-only ]; then server_only=true; shift; fi
core="${1:?expected a platform-specific One LSP VSIX or build directory}"
dest="$HOME/.local/share/one-lsp"
mkdir -p "$dest"
tmp="$(mktemp -d "$dest/install.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
packages=()
if [ -d "$core" ] && $server_only; then
  cp "$core"/{one-lsp,THIRD_PARTY_NOTICES.txt} "$tmp/"
else
  unzip -p "$core" extension/bin/one-lsp > "$tmp/one-lsp"
  unzip -p "$core" extension/THIRD_PARTY_NOTICES.txt > "$tmp/THIRD_PARTY_NOTICES.txt"
  if ! $server_only; then
    for file in "$@"; do
      name="$(basename "$file")"
      cp "$file" "$tmp/$name"
      packages+=("$dest/$name")
    done
  fi
fi
chmod 755 "$tmp/one-lsp"
"$tmp/one-lsp" --self-test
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
if $server_only; then exit 0; fi
for file in "${packages[@]}"; do mv -f "$tmp/$(basename "$file")" "$file"; done
cli="$(command -v code || true)"
if [ -z "$cli" ]; then
  for apps in /Applications "$HOME/Applications"; do
    candidate="$apps/Visual Studio Code.app/Contents/Resources/app/bin/code"
    if [ -x "$candidate" ]; then cli="$candidate"; break; fi
  done
fi
for vsix in "${packages[@]}"; do
  if [ -z "$cli" ] || ! "$cli" --install-extension "$vsix"; then
    install_message 'In VS Code, run Extensions: Install from VSIX... for these files in order.' '请在 VS Code 中执行 Extensions: Install from VSIX...，按顺序安装以下文件。' \
      'En VS Code, usa Extensions: Install from VSIX... para estos archivos en orden.' 'No VS Code, use Extensions: Install from VSIX... para os arquivos nesta ordem.' \
      'VS Code で Extensions: Install from VSIX... を実行し、次のファイルを順にインストールしてください。' 'Installiere diese Dateien in VS Code der Reihe nach über Extensions: Install from VSIX...' >&2
    printf '%s\n' "${packages[@]}" >&2
    exit 2
  fi
done
install_message 'Run Developer: Reload Window in VS Code, then open a supported source file.' '请在 VS Code 中执行 Developer: Reload Window，然后打开已启用语言的源文件。' \
  'En VS Code, ejecuta Developer: Reload Window y abre un archivo compatible.' 'No VS Code, execute Developer: Reload Window e abra um arquivo compatível.' \
  'VS Code で Developer: Reload Window を実行し、対応するソースファイルを開いてください。' 'Führe in VS Code Developer: Reload Window aus und öffne eine unterstützte Datei.'
