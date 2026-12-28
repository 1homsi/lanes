# lanes

Finds the git worktrees your coding agents leave behind, and clears the finished
ones without losing work.

```
lanes [repo]              show worktrees and what state they're in
lanes new [repo] <name>   make one in ~/lanes/<repo>/<name> and print its path
lanes clean [repo]        remove the finished ones, after asking
lanes clean --builds      clear Rust build folders nobody has used for 3 days
```

`lanes` and `lanes clean` cover the repo or folder you're in. Name a repo to pick
another, or add `--all` for every repo.

`lanes --size` adds disk use, `lanes --json` is for scripts,
`lanes new --no-fetch` skips fetching from origin, and
`lanes clean --dry-run` only shows what would go.

It asks git which worktrees each repo has, so it finds them wherever they were
made.

## What clean removes

- **Merged:** the commits are in the default branch, or a merged GitHub pull
  request contains them (this covers squash merges).
- **Empty:** nothing was ever committed, and it has sat untouched for 3 days.
- **Gone:** the folder no longer exists and only git's record is left.

It keeps everything else: uncommitted changes, unpushed commits, open pull
requests, locked worktrees, ones a program is running in, submodules, ignored
files it doesn't recognise (such as `.env`), and anything it couldn't check.
Lanes used in the last 2 hours are left alone. Each one is checked again right
before it's removed, git is never forced, and the branch always stays.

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
  "quiet_hours": 2,
  "empty_days": 3,
  "build_days": 3
}
```

`disposable` lists ignored files that are safe to lose, such as generated code.
A plain name matches anywhere; a path matches from the top of the worktree.

## Layout

```
cmd/lanes                  plugs everything together
internal/domain            the rules: what state a worktree is in, what may go
internal/app               list, create and clean, plus what they need from outside
internal/infrastructure    git, GitHub, cargo, this computer, the config file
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
