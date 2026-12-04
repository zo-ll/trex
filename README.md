# trex

A terminal (TUI) client for a [Rex](https://www.superlogical.com/rex) server.
It shows a Rex session's windows and split panes inside another terminal, the
way `tmux attach` does. Rex has no Linux desktop client yet; trex fills that
gap from the terminal.

trex speaks the server's documented protocol (`/llms.txt` on the server): a
control WebSocket for methods and events, and one data WebSocket per pane.
Each pane runs its own [libghostty-vt](https://lib.ghostty.org/vt/) terminal,
restored from the Ghostty snapshot at the start of the stream. The host
terminal is driven with [tide](https://github.com/zo-ll/tide).

Status: spike. It works for daily-driver testing; see the issues for gaps.

## Build

Needs Go, Zig 0.17 and a C compiler. `make build` builds libghostty-vt into
`.deps/` once and links it statically, so `./trex` is one binary.

```
make build
rex server start
./trex [session-label]
```

## Keys

| Keys | Action |
| --- | --- |
| `M-h/j/k/l`, `M-arrows` | Focus the pane in that direction |
| `M-H` / `M-L` | Previous / next window |
| `M-q p 3` / `5` / `7` | Split side by side; the new pane gets 30 / 50 / 70 % |
| `M-q p n` | Split one above the other |
| `M-q p k` / `p z` | Close / zoom the pane |
| `M-q w n` / `w k` | New / close window |
| `M-q d d` | Detach |
| Click | Focus a pane |
| Mouse in a program that asks for it (vim `mouse=a`, htop) | Goes to the program |
| Wheel elsewhere, or Shift+mouse | Local scrollback; trex keeps the mouse |

New shells get `DOTFILES_NO_AUTO_TMUX=1`, so a bashrc that attaches tmux
can skip it inside Rex.

## Developing with a local tide

`go.mod` pins a tide commit. To work on both, create a workspace (ignored by
git): `go work init . ../tide`.
