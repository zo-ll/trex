---
name: trex
description: trex is the terminal client in which the user sees their Rex sessions. If REX_BLOCK is set, you probably run in a trex pane, so read this before you tell the user about windows, panes, keys or the screen. Use it for "trex", its status line and marks, its key bindings, or to show the user that you need an answer.
---
<!-- Installed by trex. "trex -skill remove" removes it. -->

# trex

trex shows the windows and panes of a Rex server in a terminal, as `tmux attach` does
for tmux. Rex runs the programs, and trex is only a view of them.

## Are you in trex?

1. If `REX_BLOCK` is not set, you are not in a Rex pane. Stop here.
2. Run `rex client ls -s "$REX_BLOCK"`. It lists the clients that are attached to your
   session. `trex` in the column CLIENT means that the user can see you in trex.

That does not tell that the user looks at your pane now: they can be in another window,
or in another program.

Rex also has desktop apps. What its guide says about the app, such as menus or a
sidebar, is not in trex.

## What the user sees

- One window at a time, with its panes. A window is a "tab" in the words of Rex, and a
  pane is a "block".
- One status line at the bottom: the session, the numbered windows, and at the right the
  other sessions that need the user. A click on a window or a session goes there.
- A window has the name of the program in its focused pane, or of the folder of its
  shell. `rex window rename` gives it a fixed name.
- Marks after a window: `?` a program waits for the user, `…` it works, `✓` it is done,
  `✗` it failed, `●` it sent a notification, `!` it rang the bell, `#` new output.

Tell the user the number and the name of a window, such as "window 2, `build`".

## Control

Use the `rex` command. It changes what trex shows at once. `rex skill show` prints its guide.

- Keep the user where they are: open windows and panes with `--focus=false`, if they did not ask
  to go there.
- Do not type into a pane that you did not start, and do not close it, if the user did
  not ask.
- Do not start trex in a pane to look at something. `rex capture -b BLOCK` prints the
  text of a pane.
- If you stop or restart the Rex server, all programs of the user end, also you.

## Get the attention of the user

Some agents, such as Claude Code, report their state themselves. Then do nothing more.

A script in a pane can send a notification (the mark `●`), or a state (the marks `?`, `…`,
`✓` and `✗`):

```sh
printf '\033]9;The build is done\033\\'
printf '\033]7501;id=build:state=blocked\033\\'  # working, blocked, done or error
```

- These bytes must reach the terminal of the pane. Your own tools capture the output of
  a command, so there `printf` alone does nothing. Write to the terminal of your pane:

  ```sh
  pid=$(rex block call -b "$REX_BLOCK" process | jq .child.pid)
  printf '\033]9;I need an answer\033\\' > "/dev/$(ps -o tty= -p "$pid")"
  ```

- A state stays until the next report with the same `id`. After `blocked`, always send
  `state=done` with that `id`, or the user sees `?` for a question that is answered.
- trex gives no desktop notification about a pane that is in sight.

## Keys

trex has no keys of its own. They are in the config file of Rex, by default
`~/.config/rex/init.lua`, such as
`rex.bind("alt+h", "pane.focus", { direction = "left" })`.

- `rex keymap` lists the keys that count now. Run it before you tell the user a key.
- `rex keymap --json | jq -r .config.path` tells which file it is. After a change, run
  `rex config reload`.
- In trex, the action `client.keys` lists the keys, and `client.palette` finds actions by
  name. An action that needs arguments, such as `pane.focus`, is there only if it has a key.

All actions and their arguments: https://github.com/zo-ll/trex#keys
