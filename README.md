# trex

A terminal (TUI) client for a [Rex](https://www.superlogical.com/rex) server on Linux.
It shows a Rex session's windows and split panes inside another terminal, the
way `tmux attach` does. Rex has no Linux desktop client yet; trex fills that
gap from the terminal.

- Draws every pane of a window at once, with three split layouts, a floating
  pane, and a status line.
- Copy mode with scrollback search, session save and restore, and desktop
  notifications.
- Keys come from your Rex config file, `~/.config/rex/init.lua`. trex has no
  keys of its own.

It speaks the server's protocol (served at `/llms.txt`), draws each pane
with [libghostty-vt](https://lib.ghostty.org/vt/), and drives the host
terminal with [tide](https://github.com/zo-ll/tide).
Rex clients exist for Mac, iPhone, iPad, and Windows. trex is for Linux.

![trex attached to a Rex session: a git log on the left, git status at the top right, a test run at the bottom right, and a status line with two windows](docs/demo.png)

Status: in daily use on Linux. It is still young, so details can change between
releases; see the [issues](https://github.com/zo-ll/trex/issues) for gaps.

## Quick start

1. Start a Rex server: `rex server start`
2. Install trex with the one line under [Install](#install).
3. Give it keys. Without a config file, every key goes to the pane. This file
   starts a tmux-like `alt+q` prefix:

   ```lua
   rex.bind("alt+q>p>n", "pane.split")
   rex.bind("alt+q>p>h", "pane.focus", { direction = "left" })
   rex.bind("alt+q>p>l", "pane.focus", { direction = "right" })
   rex.bind("alt+q>1", "window.focus", { number = 1 })
   rex.bind("alt+q>c", "window.new")
   rex.bind("alt+q>d", "client.detach")
   ```

   Run `rex config reload` after you save the file.
4. Run `trex`. It attaches to the first session, or it creates one.
5. Press `alt+q`, then `p`, then `n` to split a pane.

The full list of actions and the key syntax are in [Keys](#keys).

## Install

```
s=$(curl -q -fsSL https://raw.githubusercontent.com/zo-ll/trex/main/scripts/install.sh) && sh -c "$s" install.sh
```

This puts the latest release in `~/.local/bin`, after a check of its checksum. Run it
again to update. Options go at the end, such as `sh -c "$s" install.sh --uninstall`. In a
clone, run `scripts/install.sh`:

| Option | Meaning |
| --- | --- |
| `--version 0.2.5` | Install this release, 0.2.4 or later |
| `--dir FOLDER` | Use this folder and not `~/.local/bin` |
| `--file BINARY` | Install a local build |
| `--no-skill` | Do not tell your agents about trex |
| `--uninstall` | Remove trex and its skill for agents. Your Rex config and saved sessions stay |

Each [release](https://github.com/zo-ll/trex/releases) has static
binaries for Linux, `trex-linux-amd64` and `trex-linux-arm64`, and their
`SHA256SUMS`. `THIRD_PARTY_LICENSES` has the licenses of the software in them. They link musl, so they run on any Linux distribution.

## Build

Needs Go, Zig 0.17 and a C compiler. `make build` builds libghostty-vt into
`.deps/` once and links it statically, so `./trex` is one binary.

```
make build
rex server start
./trex [session-label]
```

`make install` installs this build, and `make uninstall` removes it.

With a label, trex attaches to that session, or creates it. Without one, it
attaches to the first session. When a session ends, trex moves to the first
other session; it exits if there is none. Rex keeps a session whose last pane
closed. When you start trex in such a session, or switch to it, trex opens a new
window there.

A session that trex creates without a name, also with `session.new` and an empty
name, gets the lowest free number from 0, as in tmux: `0`, `1`, and so on.

trex does not show the session of the pane that it runs in: it would show itself
without end. `session.pick` switches to another session from inside trex, and
`session.destroy` lists the sessions and destroys the one that you pick.

`make release` builds the release binaries into `dist/`. It needs only Go
and Zig: `zig cc` cross-compiles them.

## Keys

trex has no key bindings of its own. The keys come from the Rex config
file, `~/.config/rex/init.lua`, which binds them to the trex actions
below. With no config file, every key goes to the pane. This example
translates a tmux setup with `alt+q` as the prefix:

```lua
rex.bind("alt+h", "pane.focus", { direction = "left" })
rex.bind("alt+q>p>n", "pane.split")
rex.bind("alt+q>1", "window.focus", { number = 1 })
rex.bind("alt+q>[", "copy.enter")
```

Run `rex config reload` after a change. trex then reads the new keymap at
once. Problems in the file show on the status line. A key that the file
binds to a Lua function, or to an action from `rex.action`, runs on the
server. Copy mode keeps its own keys: move with vi keys, `v` selects,
`y` or Enter copies, `q` quits. `/` and `?` search forward and backward in the
whole scrollback, and `n` and `N` go to the next and the previous match.

A binding on letters and digits, such as `alt+h` or `alt+1`, works in every terminal.
Punctuation needs more care:

- Rex takes a punctuation key only by its unshifted character: `'`, `` ` ``, `,`, `-`,
  `.`, `/`, `;`, `=`, `[`, `]` or `\`. It refuses a shifted character, such as `?`, with
  `unknown key`, and trex shows that on the status line.
- Punctuation that your layout types without shift works with alt in every terminal, such
  as `alt+.`, except `alt+[`. With ctrl, such as `ctrl+-`, and for `alt+[`, it needs a
  terminal with the kitty keyboard protocol. Other terminals send the key without ctrl,
  and send `alt+[` as the start of an escape sequence.
- For a character that needs shift, bind shift and a key. The key depends on the terminal:

| Terminal | `?` on a US keyboard | `?` on an Italian keyboard |
| --- | --- | --- |
| kitty, Ghostty or foot: the key of your layout | `alt+shift+/` | `alt+shift+'` |
| WezTerm: the key of the US layout | `alt+shift+/` | `alt+shift+/` |
| A terminal without the kitty keyboard protocol | No binding | No binding |

A terminal without the kitty keyboard protocol tells trex only the character, such as
`?`, and Rex refuses a binding on it.

<!-- keys: generated by go test ./internal/app -run Readme -update -->

| Mouse | Action |
| --- | --- |
| Click | Focus a pane |
| Mouse in a program that asks for it (vim `mouse=a`, htop) | Goes to the program |
| Wheel elsewhere, Shift+mouse, or a pane scrolled back | Local scrollback; trex keeps the mouse |
| Click on the status line | Go to the window, the list of sessions, the news or the question there |
| Wheel on the status line, also sideways | Scroll the windows, when they do not fit |
| Click and wheel in a list | Pick a line and move in the list; a click outside closes it |
| Left-button drag that trex keeps | Select text; the release copies it |

Actions that `init.lua` can bind:

| Action | What it does | Arguments |
| --- | --- | --- |
| `client.detach` | Detach |  |
| `client.keys` | Show Keys… |  |
| `client.mode.enter` | Enter Mode | `name`: the mode; `once`: leave it after one key, `false` if left out |
| `client.mode.exit` | Exit Mode |  |
| `client.mode.exit_all` | Exit All Modes |  |
| `client.palette` | Command Palette… |  |
| `client.pass_keys` | Pass Keys to the Pane |  |
| `client.question` | Answer Question… |  |
| `client.tab.next` | Next Window |  |
| `client.tab.previous` | Previous Window |  |
| `client.url.open` | Open URL | `url`: the link, which starts with `http:`, `https:` or `mailto:` |
| `copy.enter` | Copy Mode |  |
| `pane.close` | Close Pane |  |
| `pane.focus` | Focus Pane | `direction`: `left`, `down`, `up` or `right` |
| `pane.focus_waiting` | Go to a Waiting Pane |  |
| `pane.minimize_floating` | Minimize Floating Pane |  |
| `pane.move` | Move Pane | `direction`: `left`, `down`, `up` or `right`; `amount`: how far to move a floating pane, in percent of the window, 5 if left out |
| `pane.new_floating` | New Floating Pane | `width` and `height`: the size in percent of the window, 80 and 70 if left out |
| `pane.resize` | Resize Pane | `direction`: `left`, `down`, `up` or `right`; `amount`: how far to move the border, in percent of the split, 5 if left out. A floating pane gets larger with `right` and `down`, and smaller with `left` and `up`, in percent of the window |
| `pane.split` | Split Pane | `layout`: `master-stack` (the default), `horizontal` (side by side) or `vertical` (one above the other); `size`: for the last two, the new pane's share in percent, 50 if left out. `direction`, `right` or `down`, works as in other Rex clients |
| `pane.toggle_floating` | Toggle Floating Pane | `width` and `height`: the size of a new one in percent of the window, 80 and 70 if left out |
| `pane.zoom` | Zoom Pane |  |
| `session.delete_saved` | Delete Saved Session… |  |
| `session.destroy` | Destroy Session… |  |
| `session.new` | New Session… |  |
| `session.pick` | Switch Session… |  |
| `session.rename` | Rename Session… |  |
| `session.restore` | Restore Session… |  |
| `session.save` | Save Session |  |
| `session.undo_close` | Undo Close |  |
| `window.close` | Close Window… |  |
| `window.focus` | Focus Window | `number`: the window's number on the status line, from 1 |
| `window.new` | New Window |  |
| `window.rename` | Rename Window… |  |
| `window.send` | Send Window to Session… |  |

<!-- keys end -->

## Pane layouts

`pane.split` makes a new pane. Its `layout` says where the pane goes:

- `master-stack`, the default: the first pane of the window is the master, on
  the left, with half of the width. New panes go to the bottom of the stack
  on the right, where all panes have the same height. When the master closes,
  the top of the stack takes its place.
- `horizontal`: the focused pane is split, with the new pane on its right.
- `vertical`: the focused pane is split, with the new pane below it.

```lua
rex.bind("alt+q>p>n", "pane.split", { layout = "master-stack" })
rex.bind("alt+q>p>v", "pane.split", { layout = "vertical", size = 30 })
```

When a `pane.split` binding gives a layout, trex also puts a pane added by
another client, such as `rex split`, in that layout. Without a layout in a
`pane.split` binding, trex leaves the layout of another client alone.

`pane.resize` moves a border of the focused pane. The master keeps the width that
you give it when panes come and go.

`pane.move` swaps the focused pane with its neighbor. With `left`, a pane of the
stack becomes the master.

```lua
rex.mode("move", { exclusive = true })
rex.bind("alt+q>p>m", "client.mode.enter", { name = "move" })
rex.bind("move/h", "pane.move", { direction = "left" })
rex.bind("move/l", "pane.move", { direction = "right" })
rex.bind("move/enter", "client.mode.exit")
```

## Floating terminal

`pane.toggle_floating` is one key for a terminal over your panes. It opens in the
folder of the focused pane. The same key hides it and shows it again, and its
programs keep running. Each window has its own. `pane.move` moves it over the window,
and `pane.resize` changes its size.

```lua
rex.bind("alt+f", "pane.toggle_floating", { width = 80, height = 70 })
```

## Send a window to another session

`window.send` lists the other sessions, and moves the window to the one that you pick.
Its programs keep running. trex stays in the current session. If it was the last
window there, trex follows it.

```lua
rex.bind("alt+q>w>s", "window.send")
```

## Save a session

`session.save` saves the current session under its label: its windows, the layout of
their panes, also of floating ones, the zoomed pane, and the folder and program of each pane. `session.restore` lists the saved sessions,
creates the one that you pick, and switches to it. This also works after a restart of
the machine. If a session with that label runs, trex asks, and then replaces it;
`session.undo_close` brings the old one back. `session.delete_saved` deletes a save.

```lua
rex.bind("alt+q>s>s", "session.save")
rex.bind("alt+q>s>p", "session.restore")
rex.bind("alt+q>s>d", "session.delete_saved")
```

Each pane starts with a new shell. If Rex has a resume record for the program of a pane
(OSC 7577), trex saves its command and types it into the new shell. A program that a trust
rule of Rex names starts at once, with the environment variables that the rule keeps. For
the others, trex asks once, before the restore; with no, their panes get only a shell. A
command with a control character, such as a tab, also gets only a shell, and the status line
names it.

A command or a variable can hold a secret, such as a token. Only you can read the file of
the saves, but the shell of the pane can also write the typed line to its history. trex does
not save scrollback. If a restore fails halfway, the unfinished session stays, and the status line
names it. A second save with the same label replaces the first. The saves are in
`$XDG_STATE_HOME/trex/sessions.json`, by default `~/.local/state/trex/sessions.json`.

## Undo a close

`session.undo_close` brings back the pane, window or session that you closed last,
with its programs still running. Use it again for the one before. This works for
about a minute, and only until trex leaves the session or quits. Until then the
programs of a closed pane run on, and keep their ports and files.

```lua
rex.bind("alt+q>u", "session.undo_close")
```

## Notifications

trex shows news only in the status line. It sends no notification to your terminal, except
[on a phone](#notifications-on-a-phone).

A program in a pane can send a notification (OSC 9 or OSC 777). trex then marks its
window with `●` until you go there. A program that reports its status (OSC 7501), such as
an agent, gets the marks `?`, `✗`, `…` or `✓`. At the right end of the status line, trex
names the other sessions that have news for you. A click on a name goes there.

The session picker (`session.pick`) marks each session with the most urgent status of
its programs, with the marks of the status line: `?`, `✗`, `…` or `✓`, and `●` after a notification.
If the program tells what it waits for, a word after `?` says it: `permission`,
`question` or `password`.
`pane.focus_waiting` goes to the next pane where a program waits for you: first in
the session that trex shows, then in the other sessions. A notice then tells what the
program waits for, such as `claude needs a permission`, if the program reports it.

### Notifications on a phone

On a phone, you do not see the status line all the time. In
[ptero](https://github.com/zo-ll/ptero), a terminal for Android, trex also sends
notifications. It asks the terminal for its name, so you set nothing, also over ssh. For
another terminal, start trex with `TREX_NOTIFY=1`.

This trex then sends a notification (OSC 777) to its terminal when a program in any session
sends one, and when a program that reports its status, such as an agent, is done, has an
error or needs an answer. The title starts with the session, the number of the window and
its name, such as `main 2:claude is done`. At most 5 come in 30 seconds. Other trex clients,
such as the one on your computer, send none.

This works with Claude Code, Codex, Pi and OpenCode without a setting in them, because they
report their status (OSC 7501). OpenCode does not tell whether you stopped it, so trex then
also says that it is done.

trex also sends the news of the pane that you are in: it cannot know if you look at the
phone. ptero shows no notification for the terminal on its screen.

## Key modes

In a [key mode](https://www.superlogical.com/rex/docs/customize/key-modes), keys
have another meaning until you press Escape. The status line then shows the name
of the mode in place of the session, also for copy mode.
With this mode, `alt+q p r` starts to resize:

```lua
rex.mode("resize", { exclusive = true })
rex.bind("alt+q>p>r", "client.mode.enter", { name = "resize" })
rex.bind("resize/h", "pane.resize", { direction = "left" })
rex.bind("resize/l", "pane.resize", { direction = "right" })
```

## List of the keys

`client.keys` lists the keys of your config file and what they do, also those of the
key modes, such as `resize/h`. Type to filter the list. Enter runs the selected action,
and Escape closes the list. A Lua function runs only with its own key.

```lua
rex.bind("alt+q>h", "client.keys")
```

## Command palette

`client.palette` searches all actions that trex can run: the actions of trex, the
actions of your config file (`rex.action`), and those of the panes, such as Reset
Terminal. It opens empty. Type a few letters of an action, in order: it suggests the
best matches first, with their keys, such as Split Pane for `spl` or Rename Window for
`rnw`. The keys count too, so `alt+q p` finds the actions with those keys. An action
without a key is in the search too. An action that needs arguments, such as
`pane.focus`, is in it once for each of its bindings, such as Focus Pane (left). Enter
runs the selected action, and Escape closes the palette.

```lua
rex.bind("alt+q>c>l", "client.palette")
```

## Questions from your actions

An action in your config file can ask you something with `rex.ui`:

```lua
rex.action{ name = "new", title = "New…", run = function()
  local what = rex.ui.pick{ title = "New", items = {
    { id = "window.new", title = "Window" },
    { id = "pane.new_floating", title = "Floating terminal" },
    { id = "session.new", title = "Session" },
  } }
  if what then rex.client.queue(what) end
end }

rex.bind("alt+q>n", "new")
rex.bind("alt+q>a", "client.question")
```

trex shows `rex.ui.input` as a text field, and `rex.ui.pick` as a list. Enter answers,
and Escape cancels. In a list with `multiple`, Tab or a click chooses an item, and Enter
confirms. In a list with `allow_other`, the last line, such as `Use "pear"`, answers with the
text that you typed. trex does not show `placeholder`, `confirm` and `icon`.

Rex asks on all your connected apps, and the first answer counts. A question opens by
itself only if you ran its action in this trex less than 2 seconds before, and typed nothing
for a program since. Otherwise your keys could answer it by accident, so the status line
shows `New… asks`. Open the question with a click there, with `client.question`, or from the
command palette. While another dialog of trex is open, trex does not take a question, and the
action gets the reason `failed` if no other app shows it.

If another pane or session has the focus when an action ends than when it started, trex does
not run what it queued for the focused pane, such as `pane.close`. The status line tells so.
For an action that ends in less than 0.3 seconds, only the session counts.

## Links

trex passes the links that programs print (OSC 8) on to your terminal. In foot,
for example, `ctrl+shift+o` shows them and opens one.

Rex sets `BROWSER=rex-open` in its panes, so that programs open their links through your
client. trex offers the action for this, `client.url.open`: `rex open https://example.com`
opens the page on the machine where trex runs, with `xdg-open`, or `open` on macOS. It works
from every pane, also one that trex does not show. If the link does not open, `rex open`
prints the reason.

trex opens only `http:`, `https:` and `mailto:` links, and only for programs of your own
user on the same machine. It does not open files (`rex open FILE`).

## Agents

The installation gives your agents a skill, so that they know that they run in trex, what
you see there, and how to get your attention. It goes to Claude Code, also for a second account in
a folder such as `~/.claude-work`, and to `~/.agents/skills` for Codex, pi and OpenCode.
A skill with the name `trex` that you wrote stays. An agent that runs already must start again.

`trex -skill install` does the same later, for example for a new agent. `trex -skill remove`
removes the skill, and `trex -skill show` prints it. The commands of Rex have a skill of
their own: `rex skill setup`.

## Several clients

A session can be open in several clients. The panes have the size of the one
that you used last: after a key or a click, trex takes them over.

## trex on another machine

You can run trex on another machine in a pane of your local trex, for example
over ssh. Then two status lines show, and the local trex takes its keys. Bind a
key to `client.pass_keys`:

```lua
rex.bind("f12", "client.pass_keys")
```

Press F12: the local status line hides, and every other key goes to the pane.
Only the remote status line shows, with the remote marks. Press F12 again, and
the local status line and keys come back. Only a single key works to end it,
not a sequence such as `alt+q>p`.

A notice of the local trex, such as for a paste that is too large, covers the end of
the last row until the next key.

The remote trex shows its host before the session, such as `work:main`, in
another color. Over ssh, it takes the host name. Some logins, such as one into
WSL through Windows, do not pass `SSH_CONNECTION` on. Then set `TREX_HOST`:

```sh
ssh -t work 'wsl.exe -- bash -lc "TREX_HOST=work exec trex main"'
```

## Colors

trex tells the Rex server the colors of your terminal, so programs that ask for
them get the true ones. If the terminal does not tell its colors, the panes get
the built-in ones, also a pane that a script gave its own colors.

## Status line

The status line shows the session in green, its windows, and the window that you are in
in white. A click on a window goes there, and a click on the session lists all sessions.
When the line does not fit, as on a phone, scroll it with the wheel or with a swipe in
a terminal that sends one. It then shows whole names, until you go to another window.

A window has the name of the program that runs in its focused pane, such
as `vim`. A shell has the name of its folder, such as `trex`, but in your home folder
it is `bash`. A name that you give with `window.rename` stays. To go
back to the automatic name, rename the window to an empty name.

Marks after a window label:

| Mark | Meaning |
| --- | --- |
| `?` | A program waits for you (it reported "blocked" with OSC 7501) |
| `…` | A program works (it reported "working" with OSC 7501). If it also reports its progress, the percentage shows instead, such as `40%` |
| `✓` | A program is done since you were last in the window ("done" with OSC 7501) |
| `✗` | A program failed since you were last in the window ("error" with OSC 7501) |
| `●` | A program sent a notification since you were last in the window (OSC 9 or OSC 777) |
| `!` | A program rang the bell since you were last in the window |
| `#` | A pane wrote output since you were last in the window |

The right end of the line names the other sessions of the server that have news for
you, such as `? agents  ● build`. The marks are `?`, `✗`, `✓` and `●`.
Each session has only its most urgent one. A click goes to the pane that has the news. The mark goes when you visit its window, but `?` stays until
the program has its answer.

In less space, first the names of those sessions go, and then the name of your session. After that, the longest names of the other windows become shorter. The most
urgent mark stays, with the number of sessions, such as `? 3`.

trex saves when you were last in each window, in
`~/.local/state/trex/visits.json`, so that old marks do not come back when you
attach again.

## Code

`main.go` only reads the flags. The rest is in `internal/`:

| Package | Concern |
| --- | --- |
| [`app`](internal/app) | trex itself: the main loop and its state |
| [`session`](internal/session) | Connect to the server; find, create, save and recover sessions |
| [`pane`](internal/pane) | The terminal of one block, and how to draw it |
| [`layout`](internal/layout) | Where the panes of a window go on the screen |
| [`rexinput`](internal/rexinput) | Translate keys and the mouse for Rex |
| [`rexapi`](internal/rexapi) | The Rex protocol: connections, streams and messages |
| [`skill`](internal/skill) | The guide that tells agents about trex |

The files of `app`:

| Concern | Files |
| --- | --- |
| Start and main loop | `run.go`, `app.go` |
| Server events, sessions and connection | `router.go`, `sessionstate.go`, `view.go`, `sessions.go`, `streams.go`, `reconnect.go`, `perform.go`, `openurl.go`, `owner.go` |
| Keys and mouse | `input.go`, `keymap.go`, `keys.go`, `palette.go`, `modes.go`, `actions.go`, `mouse.go` |
| Copy mode, clipboard and questions | `copymode.go`, `search.go`, `clipboard.go`, `modal.go` |
| New panes: the master and stack layout | `stack.go` |
| Floating terminals | `floating.go` |
| Saved sessions | `saved.go` |
| Undo of a close | `undo.go` |
| The focus of the host terminal | `focus.go` |
| Notifications for the host terminal | `notify.go` |
| Screen | `relayout.go`, `frame.go`, `statusline.go`, `status.go`, `news.go`, `names.go`, `theme.go`, `visits.go` |
| Work while idle | `idle.go` |

## Developing

`make check` runs what every change must pass; its integration tests need
`rex server start`. `go.mod` pins a tide version or commit. To work on both, create a workspace (ignored by
git): `go work init . ../tide`.

`make bench` compares trex with tmux: key latency, output speed, start
time, memory and CPU time. It needs `tmux` and `rex`, uses servers of its
own, and takes a few minutes. CI does not run it.

## Contributing

Issues are welcome. Pull requests are not accepted.
See [CONTRIBUTING.md](.github/CONTRIBUTING.md).

## License

MIT. Releases have the licenses of the included software in
`THIRD_PARTY_LICENSES`.
