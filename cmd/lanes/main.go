// Command lanes keeps git worktrees in one place and clears the finished ones.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/cli"
	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/agents"
	"github.com/1homsi/lanes/internal/infrastructure/cargo"
	"github.com/1homsi/lanes/internal/infrastructure/config"
	"github.com/1homsi/lanes/internal/infrastructure/copies"
	"github.com/1homsi/lanes/internal/infrastructure/git"
	"github.com/1homsi/lanes/internal/infrastructure/github"
	"github.com/1homsi/lanes/internal/infrastructure/system"
)

func main() {
	if err := cli.Run(os.Args[1:], build); err != nil {
		fmt.Fprintln(os.Stderr, "lanes:", err)
		os.Exit(1)
	}
}

// build plugs the real git, GitHub and computer into the application.
func build() (*app.Service, error) {
	c, err := config.Load()
	if err != nil {
		return nil, err
	}
	hours := func(h float64) time.Duration { return time.Duration(h * float64(time.Hour)) }
	return &app.Service{
		Repos:        git.Repos{Scan: append([]string{c.Root}, c.Scan...)},
		Worktrees:    git.Worktrees{PullRequests: github.PullRequests},
		BuildFolders: cargo.Builds{},
		Machine:      system.Machine{},
		Copies:       copies.Folder(c.Copies),
		Agents:       agents.Files{},
		Rules: domain.Rules{
			Quiet:      hours(c.QuietHours),
			EmptyAfter: hours(c.EmptyDays * 24),
			BuildAfter: hours(c.BuildDays * 24),
			Disposable: c.Disposable,
			SaveUpTo:   int64(c.SaveMB * 1e6),
			SaveFor:    hours(c.SaveDays * 24),
		},
		Root: c.Root,
		Now:  time.Now,
	}, nil
}
