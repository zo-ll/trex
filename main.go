// trex is a terminal (TUI) client for a Rex server: it shows a Rex session's
// windows and panes inside another terminal, like tmux attach.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"

	"github.com/zo-ll/trex/internal/app"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
	"github.com/zo-ll/trex/internal/skill"
)

func main() {
	// Most work of trex runs on one main loop. More threads only wake up and
	// look for work after each read: with the events of all sessions, that
	// cost more CPU than it saved, and it made trex no faster. A GOMAXPROCS
	// in the environment still decides.
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(1)
	}
	sock := flag.String("S", rexapi.DefaultSocket(), "Rex server socket")
	showVersion := flag.Bool("version", false, "print the version and exit")
	agents := flag.String("skill", "", "`install` the guide that tells agents about trex, remove it, or show it")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: trex [-S socket] [session-label]\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("trex", session.Version())
		return
	}
	if *agents != "" {
		if err := runSkill(*agents); err != nil {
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

func runSkill(what string) error {
	var dirs []string
	var err error
	verb := "Installed"
	switch what {
	case "install":
		dirs, err = skill.Install()
	case "remove":
		verb = "Removed"
		dirs, err = skill.Remove()
	case "show":
		fmt.Print(skill.Text)
	default:
		err = fmt.Errorf("-skill takes install, remove or show, not %q", what)
	}
	for _, dir := range dirs {
		fmt.Println(verb, "the skill for agents:", dir)
	}
	return err
}
