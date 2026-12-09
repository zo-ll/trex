// trex is a terminal (TUI) client for a Rex server: it shows a Rex session's
// windows and panes inside another terminal, like tmux attach.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/zo-ll/trex/internal/app"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
	"github.com/zo-ll/trex/internal/style"
)

func main() {
	sock := flag.String("S", rexapi.DefaultSocket(), "Rex server socket")
	showVersion := flag.Bool("version", false, "print the version and exit")
	printStyle := flag.Bool("print-style", false, "print the built-in style, every name with its value, as Lua for the config file, and exit")
	checkStyle := flag.Bool("check-style", false, "check the style of the config file of the server, and exit")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: trex [-S socket] [session-label]\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	switch {
	case *showVersion:
		fmt.Println("trex", session.Version())
		return
	case *printStyle:
		fmt.Print(style.Lua())
		return
	case *checkStyle:
		if err := app.CheckStyle(*sock, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "trex:", err)
			os.Exit(1)
		}
		return
	}
	if err := app.Run(*sock, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "trex:", err)
		os.Exit(1)
	}
}
