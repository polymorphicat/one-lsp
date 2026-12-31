package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/polymorphicat/one-lsp/internal/deps"
	"github.com/polymorphicat/one-lsp/internal/server"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(server.Version)
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "service" {
		if len(os.Args) == 4 && os.Args[2] == "memory" && (os.Args[3] == "on" || os.Args[3] == "off") {
			if err := service("memory-" + os.Args[3]); err != nil {
				log.Fatal(err)
			}
			return
		}
		if len(os.Args) != 3 {
			log.Fatal("usage: one-lsp service ensure|status|restart|stop|memory [on|off]")
		}
		if err := service(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "import" {
		help := terminalHelp()
		fs := flag.NewFlagSet("import", flag.ExitOnError)
		tool := fs.String("tool", "", help.maven)
		wrapper := fs.Bool("wrapper", false, help.wrapper)
		fs.Parse(os.Args[2:])
		if fs.NArg() < 1 {
			log.Fatal("usage: one-lsp import [--tool maven|gradle] [--wrapper] DIR [build flags]")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		b, err := deps.Import(ctx, fs.Arg(0), *tool, *wrapper, fs.Args()[1:], os.Stderr)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Imported %s build (%d modules)\n", b.Tool, len(b.Modules))
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "forget" {
		if err := deps.Forget(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && (os.Args[1] == "sync" || os.Args[1] == "sync-sources" || os.Args[1] == "classpath") {
		online := os.Args[1] != "classpath"
		var res deps.Result
		if os.Args[1] == "sync-sources" {
			res = deps.SyncSources(os.Args[2], os.Stderr)
		} else if online {
			res = deps.Sync(os.Args[2], os.Stderr)
		} else {
			res = deps.Resolve(os.Args[2])
		}
		fmt.Printf("%s: %d jars, %d missing, %d issues\n", os.Args[2], len(res.Jars), len(res.Missing), len(res.Errors))
		if res.Build != nil {
			fmt.Printf("Imported %s build (%d modules)\n", res.Build.Tool, len(res.Build.Modules))
		}
		if !online {
			for _, path := range res.Jars {
				fmt.Println(path)
			}
		}
		for _, coord := range res.Missing {
			fmt.Println("missing JAR", coord)
		}
		for _, issue := range res.Errors {
			fmt.Println(issue)
		}
		if len(res.Missing)+len(res.Errors) > 0 {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "--snapshot-command" || os.Args[1] == "--plot-command" || os.Args[1] == "--self-test") {
		path, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		path, err = filepath.Abs(path)
		if err != nil {
			log.Fatal(err)
		}
		if os.Args[1] == "--self-test" {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := server.CheckSnapshotCommand(ctx, path); err != nil {
				log.Fatal(err)
			}
			fmt.Println("PASS  Snapshot V1 a.ts (0,16)  V2 a.ts (1,16)  UTF-16  references")
			return
		}
		if err := json.NewEncoder(os.Stdout).Encode([]string{path, "--stdio", "--snapshot"}); err != nil {
			log.Fatal(err)
		}
		return
	}
	help := terminalHelp()
	flag.Usage = func() {
		help.print(flag.CommandLine.Output())
		flag.PrintDefaults()
	}
	socket := flag.String("socket", "", help.socket)
	stdio := flag.Bool("stdio", true, help.stdio)
	snapshot := flag.Bool("snapshot", false, help.snapshot)
	timeout := flag.Duration("request-timeout", 30*time.Second, help.timeout)
	flag.Parse()
	if !*stdio || flag.NArg() != 0 || *timeout <= 0 {
		log.Fatal("usage: one-lsp [--stdio] [--snapshot] [--request-timeout=30s]")
	}
	if *socket != "" {
		if *snapshot {
			log.Fatal("--socket only serves workspaces")
		}
		if err := serveSocket(*socket); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := runStdio(*snapshot, *timeout); err != nil {
		log.Fatal(err)
	}
}
