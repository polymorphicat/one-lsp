package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// The terminal and each editor have independent locales. Machine-readable
// service status, LSP responses and flags never depend on the daemon's LANG.
type helpText struct {
	usage, socket, stdio, snapshot, timeout, maven, wrapper string
}

func terminalHelp() helpText {
	language := ""
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if language = os.Getenv(key); language != "" {
			break
		}
	}
	if i := strings.IndexAny(language, "_.-@"); i >= 0 {
		language = language[:i]
	}
	switch strings.ToLower(language) {
	case "zh":
		return helpText{"用法", "在私有 Unix 套接字上共享已保存文件的索引", "通过标准输入输出使用 LSP", "以只读模式打开一个修订", "快照模式的单次请求超时时间", "maven 或 gradle", "使用项目的构建包装器"}
	case "es":
		return helpText{"Uso", "compartir el índice de archivos guardados mediante un socket Unix privado", "usar LSP por la entrada y salida estándar", "abrir una revisión en modo de solo lectura", "tiempo límite por solicitud en modo de instantánea", "maven o gradle", "usar el wrapper del proyecto"}
	case "pt":
		return helpText{"Uso", "compartilhar o índice de arquivos salvos em um socket Unix privado", "usar LSP pela entrada e saída padrão", "abrir uma revisão em modo somente leitura", "tempo limite por solicitação no modo de snapshot", "maven ou gradle", "usar o wrapper do projeto"}
	case "ja":
		return helpText{"使い方", "非公開の Unix ソケットで保存済みファイルのインデックスを共有", "標準入出力で LSP を使用", "リビジョンを読み取り専用で開く", "スナップショット内のリクエストごとの制限時間", "maven または gradle", "プロジェクトのラッパーを使用"}
	case "de":
		return helpText{"Aufruf", "Index gespeicherter Dateien über einen privaten Unix-Socket teilen", "LSP über die Standardein- und -ausgabe verwenden", "eine Revision schreibgeschützt öffnen", "Zeitlimit pro Anfrage im Snapshot-Modus", "maven oder gradle", "Projekt-Wrapper verwenden"}
	default:
		return helpText{"Usage", "share saved workspace scans on a private Unix socket", "use LSP over standard input and output", "read-only single revision", "per-request deadline in snapshot mode", "maven or gradle", "use this project's wrapper"}
	}
}

func (h helpText) print(w io.Writer) {
	fmt.Fprintln(w, h.usage)
	fmt.Fprintln(w, `  one-lsp [--stdio] [--snapshot] [--request-timeout=30s]
  one-lsp --socket PATH
  one-lsp service ensure|status|restart|stop|memory [on|off]
  one-lsp import [--tool maven|gradle] [--wrapper] DIR [FLAGS]
  one-lsp sync|sync-sources|classpath|forget DIR
  one-lsp --version | --snapshot-command | --self-test`)
}
