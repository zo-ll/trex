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
)

func main() {
	sock := flag.String("S", rexapi.DefaultSocket(), "Rex server socket")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: trex [-S socket] [session-label]\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("trex", session.Version())
		return
	}
	if err := app.Run(*sock, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "trex:", err)
		os.Exit(1)
	}
}
