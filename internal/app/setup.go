package app

import (
	"fmt"

	"github.com/1homsi/lanes/internal/domain"
)

// Agents finds and changes the instruction files of coding agents.
type Agents interface {
	// Installed lists the file each agent on this computer reads in every chat.
	// The files themselves may not exist yet.
	Installed() ([]AgentFile, error)
	// Read returns "" for a file that doesn't exist.
	Read(path string) (string, error)
	// Write replaces a file in one step.
	Write(path, text string) error
}

// AgentFile is one instruction file. Agent is empty if a person named the file.
type AgentFile struct {
	Agent, Path string
}

// RuleChange is what setup would do to one file.
type RuleChange struct {
	AgentFile
	Current bool // nothing to do
	Err     error
	text    string
}

// PlanSetup works out how to tell every installed agent about lanes, plus the
// agents that read the extra files. It changes nothing.
func (s *Service) PlanSetup(extra []string) ([]RuleChange, error) {
	files, err := s.Agents.Installed()
	if err != nil {
		return nil, err
	}
	for _, p := range extra {
		files = append(files, AgentFile{Path: p})
	}
	var plan []RuleChange
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		c := RuleChange{AgentFile: f}
		var before string
		if before, c.Err = s.Agents.Read(f.Path); c.Err == nil {
			c.text, c.Err = domain.WithRule(before)
			c.Current = c.Err == nil && c.text == before
		}
		plan = append(plan, c)
	}
	return plan, nil
}

// Setup carries out one change.
func (s *Service) Setup(c RuleChange) error {
	if c.Err != nil || c.Current {
		return c.Err
	}
	if err := s.Agents.Write(c.Path, c.text); err != nil {
		return fmt.Errorf("%s: %w", c.Path, err)
	}
	return nil
}
