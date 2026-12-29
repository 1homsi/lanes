package system

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOnlyIdleHelpersLeaveAFolderFree(t *testing.T) {
	lane := t.TempDir()
	if err := os.WriteFile(filepath.Join(lane, "server-mcp.js"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(lane, "mcp"), 0o700); err != nil { // not what "browse mcp" runs
		t.Fatal(err)
	}
	const agent = "/Users/me/Library/Application Support/x/opencode-cli"
	// Each command is one process, started by the one before it.
	for name, c := range map[string]struct {
		chain [][]string
		free  bool
	}{
		"mcp server":             {[][]string{{agent, "serve"}, {"/bin/github-mcp-server", "stdio"}}, true},
		"mcp subcommand":         {[][]string{{"claude"}, {"/bin/browse", "mcp"}}, true},
		"language server":        {[][]string{{"claude"}, {"gopls", "serve"}}, true},
		"node package":           {[][]string{{"codex"}, {"node", "/usr/lib/node_modules/@playwright/mcp/cli.js"}}, true},
		"python module":          {[][]string{{"codex"}, {"python3", "-m", "mcp_server_git"}}, true},
		"agent is a node script": {[][]string{{"node", "/opt/bin/gemini"}, {"x-mcp"}}, true},
		"npx":                    {[][]string{{"claude"}, {"npx", "-y", "@playwright/mcp@latest"}}, true},
		"under npx and a shell": {[][]string{{"claude"}, {"npm", "exec", "@playwright/mcp"},
			{"sh", "-c", "playwright-mcp"}, {"node", "/x/node_modules/.bin/playwright-mcp"}}, true},

		"the agent":                     {[][]string{{"zsh"}, {"claude"}}, false},
		"agent about mcp":               {[][]string{{"opencode"}, {"claude", "mcp"}}, false},
		"server started by hand":        {[][]string{{"zsh"}, {"github-mcp-server", "stdio"}}, false},
		"server from the agent's shell": {[][]string{{"claude"}, {"zsh", "-c", "x"}, {"github-mcp-server"}}, false},
		"tests":                         {[][]string{{"claude"}, {"go", "test", "./mcp"}}, false},
		"npm script":                    {[][]string{{"claude"}, {"npm", "run", "mcp"}}, false},
		"npx tests":                     {[][]string{{"claude"}, {"npx", "vitest", "mcp"}}, false},
		"tool in a repo called mcp":     {[][]string{{"claude"}, {"node", "/src/my-mcp/node_modules/vite/bin/vite.js"}}, false},
		"dev server":                    {[][]string{{"claude"}, {"node", "server.js"}}, false},
		"work done by a server":         {[][]string{{"claude"}, {"rust-analyzer"}, {"cargo", "check"}}, false},
		"shell opened by a server":      {[][]string{{"claude"}, {"shell-mcp"}, {"sh", "-c", "make"}}, false},
		"script in the lane":            {[][]string{{"claude"}, {"node", "server-mcp.js"}}, false},
		"script in the lane, full path": {[][]string{{"claude"}, {"node", filepath.Join(lane, "server-mcp.js")}}, false},
		"unknown command":               {[][]string{{"claude"}, nil}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var all []process
			for i, args := range c.chain {
				all = append(all, process{pid: i + 2, parent: i + 1, args: args})
			}
			all[len(all)-1].folder = lane
			used := slices.ContainsFunc(inUse(all), func(p string) bool { return strings.HasPrefix(p, lane) })
			if used == c.free {
				t.Errorf("in use = %v, want %v", used, !c.free)
			}
		})
	}
}

func TestProgramInsideTheLaneAlwaysCounts(t *testing.T) {
	got := inUse([]process{
		{pid: 2, args: []string{"claude"}},
		{pid: 3, parent: 2, args: []string{"my-mcp"}, folder: "/lane", files: []string{"/lane/bin/my-mcp"}},
	})
	if !slices.Equal(got, []string{"/lane/bin/my-mcp"}) {
		t.Errorf("got %q", got)
	}
}

func TestParentLoopEnds(t *testing.T) {
	inUse([]process{
		{pid: 2, parent: 3, args: []string{"npx", "x-mcp"}, folder: "/lane"},
		{pid: 3, parent: 2, args: []string{"npx", "x-mcp"}, folder: "/lane"},
	})
}

func TestReadingLsofAndPs(t *testing.T) {
	all := withCommands(
		parseLsof("p10\nfcwd\nn/\nftxt\nn/Apps/My Agent/opencode-cli\np11\nfcwd\nn/lane one\nftxt\nn/bin/x-mcp\np12\nfcwd\nn/lane two\n"),
		"   10     1 /Apps/My Agent/opencode-cli\n   11    10 /bin/x-mcp\n",
		"   10 /Apps/My Agent/opencode-cli serve\n   11 /bin/x-mcp stdio\n")
	want := []string{"/Apps/My Agent/opencode-cli", "/", "/bin/x-mcp", "/bin/x-mcp", "/lane two"}
	if got := inUse(all); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if inUse(parseLsof("")) != nil {
		t.Error("no output must mean unknown")
	}
}
