#!/bin/bash
# Install only the supplied VSIXs, or explicitly publish a standalone server.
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

base="$(cd "$(dirname "$0")" && pwd)"
if [ "${1:-}" = --server-only ]; then
  core="${2:?expected a server VSIX or build directory}"
  if [ -d "$core" ]; then exec "$base/install-server.sh" "$core"; fi
  extract="$(mktemp -d "${TMPDIR:-/tmp}/one-lsp-server.XXXXXXXX")"
  trap 'rm -rf -- "$extract"' EXIT
  unzip -p "$core" extension/bin/one-lsp > "$extract/one-lsp"
  unzip -p "$core" extension/THIRD_PARTY_NOTICES.txt > "$extract/THIRD_PARTY_NOTICES.txt"
  "$base/install-server.sh" "$extract"
  exit
fi
if [ "$#" -eq 0 ]; then echo 'Expected at least one VSIX' >&2; exit 1; fi
packages=("$@")
for file in "${packages[@]}"; do test -f "$file" || { echo "Missing $file" >&2; exit 1; }; done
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
    # Source installs build in a temporary directory that disappears on exit.
    saved="$(mktemp -d "$HOME/one-lsp-vsix.XXXXXXXX")"
    cp "${packages[@]}" "$saved/"
    printf '%s\n' "$saved"/*.vsix >&2
    exit 2
  fi
done
install_message 'Run Developer: Reload Window in VS Code, then open a supported source file.' '请在 VS Code 中执行 Developer: Reload Window，然后打开已启用语言的源文件。' \
  'En VS Code, ejecuta Developer: Reload Window y abre un archivo compatible.' 'No VS Code, execute Developer: Reload Window e abra um arquivo compatível.' \
  'VS Code で Developer: Reload Window を実行し、対応するソースファイルを開いてください。' 'Führe in VS Code Developer: Reload Window aus und öffne eine unterstützte Datei.'
