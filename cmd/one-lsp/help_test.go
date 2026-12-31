package main

import (
	"strings"
	"testing"
)

func TestTerminalLocales(t *testing.T) {
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	for code, want := range map[string]string{
		"zh_CN.UTF-8": "用法", "es-MX": "Uso", "pt_BR": "Uso", "ja_JP.UTF-8": "使い方", "de_AT": "Aufruf", "C.UTF-8": "Usage", "xx": "Usage",
	} {
		t.Setenv("LANG", code)
		var s strings.Builder
		terminalHelp().print(&s)
		if !strings.HasPrefix(s.String(), want+"\n") || !strings.Contains(s.String(), "--version") {
			t.Fatal(code, s.String())
		}
	}
	t.Setenv("LC_MESSAGES", "ja")
	if terminalHelp().usage != "使い方" {
		t.Fatal("LC_MESSAGES precedence")
	}
	t.Setenv("LC_ALL", "de")
	if terminalHelp().usage != "Aufruf" {
		t.Fatal("LC_ALL precedence")
	}
}
