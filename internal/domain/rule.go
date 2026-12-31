package domain

import (
	"errors"
	"strings"
)

const (
	ruleStart = "<!-- lanes:start (written by `lanes setup`, which replaces this block) -->"
	ruleEnd   = "<!-- lanes:end -->"
)

// rule is what coding agents are told. They read it in every chat, so it's
// short.
const rule = "# Worktrees\n" + `
- Before changing code in a repo, work in a lane, not the main folder. Helpers working at the same time each get one lane and keep using it: never make a new lane for each step. Small one-off edits can stay in the main folder if nobody else is working there.
- To make a git worktree, run ` + "`lanes new <repo> <name>` (or `lanes new <name>` inside the repo). It prints the new folder's path. Don't use `git worktree add`" + ` or put worktrees anywhere else.
- Clean up behind yourself: once your lane's work is merged, leave its folder, stop anything you started in it, and run ` + "`lanes done <repo> <name>`" + `. It keeps the branch. If you're a helper, leave this to the main chat.
- If ` + "`lanes done`" + ` refuses, tell the user which lane is left and why. Never delete a worktree folder by hand, use ` + "`git worktree remove`" + ` or force it.
- Run ` + "`lanes --all`" + ` to see every worktree and its state. Only run ` + "`lanes clean`" + ` when the user asks for a cleanup.
`

// WithRule returns an agent's instructions with the rule added, or brought up
// to date if it's already there. Everything else stays as it was.
func WithRule(text string) (string, error) {
	block := ruleStart + "\n" + rule + ruleEnd
	const start, end = "<!-- lanes:start", ruleEnd
	switch starts, ends := strings.Count(text, start), strings.Count(text, end); {
	case starts == 0 && ends == 0:
		if text = strings.TrimRight(text, "\n"); text != "" {
			text += "\n\n"
		}
		return text + block + "\n", nil
	case starts == 1 && ends == 1 && strings.Index(text, start) < strings.Index(text, end):
		before, rest, _ := strings.Cut(text, start)
		_, after, _ := strings.Cut(rest, end)
		return before + block + after, nil
	}
	return "", errors.New("its lanes:start and lanes:end markers don't pair up, so fix them by hand")
}
