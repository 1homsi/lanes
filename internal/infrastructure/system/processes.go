package system

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// process is one running program. Fields that couldn't be read are empty.
type process struct {
	pid, parent int
	args        []string
	folder      string   // where it was started
	files       []string // the program it runs
}

// inUse lists the folders and files the processes need. Coding agents start tool
// servers in every folder they open and leave them idle there, so those only
// need their own program, not the folder.
func inUse(all []process) []string {
	byPID := make(map[int]process, len(all))
	for _, p := range all {
		byPID[p.pid] = p
	}
	var paths []string
	for _, p := range all {
		paths = append(paths, p.files...)
		if p.folder == "" {
			continue
		}
		if isHelper(p, byPID, 0) {
			paths = append(paths, p.ownFiles()...)
		} else {
			paths = append(paths, p.folder)
		}
	}
	return paths
}

// isHelper says whether p is a tool server that a coding agent started. Commands
// an agent runs can also have the agent as their parent, because shells replace
// themselves with the last command, so p must look like a server too.
func isHelper(p process, byPID map[int]process, depth int) bool {
	parent, ok := byPID[p.parent]
	if !ok || depth > 5 { // process ids can be reused, which could make a loop
		return false
	}
	if isServer(p.args) && agents[program(parent.args)] {
		return true
	}
	// npx and the like start the real server, sometimes through a shell.
	between := isServer(p.args) || shells[base(first(p.args))]
	started := launchedPackage(parent.args) != "" || shells[base(first(parent.args))]
	return between && started && isHelper(parent, byPID, depth+1)
}

// ownFiles lists the files named in p's arguments, such as the script it runs.
func (p process) ownFiles() []string {
	var files []string
	for _, arg := range p.args {
		if !filepath.IsAbs(arg) {
			arg = filepath.Join(p.folder, arg)
			if info, err := os.Stat(arg); err != nil || !info.Mode().IsRegular() {
				continue
			}
		}
		files = append(files, arg)
	}
	return files
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, name := range names {
		m[name] = true
	}
	return m
}

var (
	agents = set("opencode", "opencode-cli", "claude", "codex", "gemini", "agy", "amp", "cursor-agent")
	shells = set("sh", "bash", "zsh", "dash", "fish")
	// These run the script or module named in their arguments.
	interpreters = set("node", "bun", "deno", "python", "python3", "ruby")
	// These run a package named in their arguments; the value is the word that
	// has to come first, if any.
	launchers = map[string]string{"npx": "", "uvx": "", "bunx": "", "npm": "exec", "bun": "x", "pnpm": "dlx"}

	languageServers = set("gopls", "rust-analyzer", "tsserver", "clangd", "sourcekit-lsp", "lua-language-server",
		"typescript-language-server", "pyright-langserver", "bash-language-server", "yaml-language-server",
		"vscode-eslint-language-server", "vscode-json-language-server", "vscode-css-language-server",
		"vscode-html-language-server")
)

// isServer recognizes MCP servers and language servers by name: the program, the
// script or package it runs, or a subcommand that is just "mcp".
func isServer(args []string) bool {
	if len(args) == 0 || agents[program(args)] {
		return false
	}
	if len(args) > 1 && args[1] == "mcp" && !interpreters[base(args[0])] && launchedPackage(args) == "" {
		return true
	}
	name := program(args)
	if pkg := launchedPackage(args); pkg != "" {
		name = pkg
	}
	return languageServers[name] || hasWord(name, "mcp") || strings.HasPrefix(name, "@modelcontextprotocol/")
}

// program names what args runs, looking past an interpreter to its script.
func program(args []string) string {
	name := base(first(args))
	if !interpreters[name] {
		return name
	}
	for i, arg := range args[1:] {
		if arg == "-m" && i+2 < len(args) {
			return args[i+2]
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		// The package name says more than cli.js. Folders above node_modules are
		// the user's own and mean nothing here.
		if i := strings.LastIndex(arg, "node_modules/"); i >= 0 {
			parts := strings.Split(arg[i+len("node_modules/"):], "/")
			if len(parts) > 2 && strings.HasPrefix(parts[0], "@") {
				return parts[0] + "/" + parts[1]
			}
			if parts[0] != ".bin" {
				return parts[0]
			}
		}
		return base(arg)
	}
	return name
}

// launchedPackage names the package that npx or similar was told to run.
func launchedPackage(args []string) string {
	verb, ok := launchers[base(first(args))]
	if !ok {
		return ""
	}
	for _, arg := range args[1:] {
		switch {
		case strings.HasPrefix(arg, "-"):
		case verb == "":
			return arg
		case arg == verb:
			verb = ""
		default:
			return ""
		}
	}
	return ""
}

func hasWord(name, word string) bool {
	return slices.Contains(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return strings.ContainsRune("-_./@", r)
	}), word)
}

func base(path string) string { return strings.TrimSuffix(filepath.Base(path), ".exe") }

func first(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
