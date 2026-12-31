# lanes

Finds the git worktrees your coding agents leave behind, and clears the finished
ones without losing work.

```
lanes [repo]              show worktrees and what state they're in
lanes new [repo] <name>   make one in ~/lanes/<repo>/<name> and print its path
lanes done [repo] <name>  remove one you've finished with, right away
lanes clean [repo]        remove all the finished ones, after asking
lanes clean --builds      clear Rust build folders nobody has used for 3 days
lanes setup [file...]     tell your coding agents to use lanes
```

`lanes` and `lanes clean` cover the repo or folder you're in. Name a repo to pick
another, or add `--all` for every repo.

`lanes --size` adds disk use, `lanes --json` is for scripts,
`lanes new --no-fetch` skips fetching from origin, and
`lanes clean --dry-run` only shows what would go.

It asks git which worktrees each repo has, so it finds them wherever they were
made.

## Set up your agents

Agents only use lanes if they're told to. `lanes setup` adds a short rule to the
file each one reads in every chat: Claude Code, Codex, OpenCode and Gemini, if
they're installed. It shows the files and asks first, and leaves the rest of each
file alone. Name other files to include them, and run it again after an update.
OpenCode reads Claude's file when it has none of its own, so then only that one
changes.

The rule tells agents to work in a lane, and to run `lanes done` once it's merged.

## What clean removes

- **Merged:** the commits are in the default branch, or a merged GitHub pull
  request contains them (this covers squash merges).
- **Contained:** another lane has all its commits and more, as when each step of
  some work got its own lane. The last lane in the chain stays.
- **Empty:** nothing was ever committed, and it has sat untouched for 3 days.
- **Gone:** the folder no longer exists and only git's record is left.

It keeps everything else: uncommitted changes, unpushed commits, open pull
requests, locked worktrees, ones a program is running in, submodules, and
anything it couldn't check. MCP and language servers that a coding agent left
idle there don't count as a running program. Lanes used in the last 2 hours are
left alone. Each one is checked again right before it's removed, git is never
forced, and the branch always stays.

`lanes done <name>` follows the same rules for one lane, but doesn't wait: naming
it says you're finished with it. It also fetches if the merge isn't visible yet.

## Ignored files

Git ignores folders a build can remake, but also things like `.env`. So:

- **Known build folders** such as `node_modules`, and exact copies of a file in
  the main checkout, just go.
- **Anything else** is first copied to `~/.local/state/lanes/saved`, which only
  you can read. A later `done` or `clean` deletes copies older than 30 days.
- **Over 100 MB** of anything else keeps the lane, and `clean` says which folders
  to look at.

It doesn't look for separate clones, containers or databases.

## Build folders

Every worktree gets its own Rust `target` folder, often several GB.
`lanes clean --builds` lists the ones unused for 3 days, in worktrees and main
checkouts, and clears them after asking. The only cost is a full build next time.

It only takes folders that cargo made and git ignores. It skips running builds,
and folders a program is running from. Running a built program counts as using
it. Finished apps in `bundle` folders stay, but other release builds go.

## Install

For macOS and Linux:

```
go install github.com/1homsi/lanes/cmd/lanes@latest
```

Or download a build from [Releases](https://github.com/1homsi/lanes/releases) and
put `lanes` somewhere on your `PATH`. The builds aren't signed by Apple, so if
you download one with a browser on a Mac, run
`xattr -d com.apple.quarantine lanes` first.

It needs git and `lsof`. `gh` is optional, but without it squash-merged work is
kept, because it can't be proven merged.

## Settings

`~/.config/lanes/config.json`, where every field is optional:

```json
{
  "root": "~/lanes",
  "scan": ["~/dev"],
  "disposable": ["gen", "api/generated"],
  "save_mb": 100,
  "save_days": 30,
  "quiet_hours": 2,
  "empty_days": 3,
  "build_days": 3
}
```

`disposable` lists ignored files that are safe to lose without a copy, such as
generated code. A plain name matches anywhere; a path matches from the top of the
worktree. Set `save_mb` to 0 to keep lanes with other ignored files instead of
copying them.

## Layout

```
cmd/lanes                  plugs everything together
internal/domain            the rules: what state a worktree is in, what may go
internal/app               list, create and clean, plus what they need from outside
internal/infrastructure    git, GitHub, cargo, agents, this computer, the config file
internal/cli               arguments and output
```

`domain` imports nothing else from here and never runs a command, so every rule
about deleting is tested without git. To change what `clean` may remove, start in
`internal/domain/judge.go`.

## Rule for agents

Add this to `CLAUDE.md` or `AGENTS.md`:

```markdown
# Worktrees

- To make a git worktree, run `lanes new <repo> <name>` (or `lanes new <name>` inside the repo). It prints the new folder's path. Don't use `git worktree add` or put worktrees anywhere else.
- Run `lanes --all` to see every worktree and its state.
- Only run `lanes clean` when the user asks for a cleanup. Never delete a worktree folder by hand.
```

## Development

`make test` runs the tests and `make install` puts your build in `~/.local/bin`.
To release, run the **Release** workflow from the Actions tab. It tests, tags and
publishes; leave the version empty to bump the minor one.

## License

MIT
