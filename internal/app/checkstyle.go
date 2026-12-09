package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
	"github.com/zo-ll/trex/internal/style"
)

// CheckStyle asks the server at sock for the style of its config file, and
// writes each problem to out. It fails if there is a problem.
func CheckStyle(sock string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, sock, "trex-style-check", session.Version(), "")
	if err != nil {
		return fmt.Errorf("connect to %s: %w", sock, err)
	}
	defer c.Close()
	var r struct {
		Result any `json:"result"`
	}
	err = c.Call(ctx, "client.action", map[string]any{"action": style.Action}, &r)
	var rerr *rexapi.Error
	if errors.As(err, &rerr) && rerr.Code == "not_found" {
		fmt.Fprintf(out, "The config file has no %s action: trex uses the built-in style.\n", style.Action)
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", style.Action, err)
	}
	cfg, ok := r.Result.(map[string]any)
	if r.Result != nil && !ok {
		return fmt.Errorf("%s returned %T, not a table of names", style.Action, r.Result)
	}
	_, errs := style.Parse(cfg)
	for _, e := range errs {
		fmt.Fprintln(out, e)
	}
	if len(errs) > 0 {
		if len(errs) == 1 {
			return fmt.Errorf("1 problem in the style")
		}
		return fmt.Errorf("%d problems in the style", len(errs))
	}
	fmt.Fprintf(out, "The style is good: %d names changed.\n", len(cfg))
	return nil
}
