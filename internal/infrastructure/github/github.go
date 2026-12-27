// Package github looks up pull requests with the gh command.
package github

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/system"
)

var repoURL = regexp.MustCompile(`github[^:/]*[:/]+([^/]+/[^/]+?)(\.git)?/?$`)

// PullRequests returns those opened from branch in the repo at a remote URL.
func PullRequests(remote, branch string) ([]domain.PullRequest, error) {
	m := repoURL.FindStringSubmatch(remote)
	if m == nil {
		return nil, errors.New("not on GitHub")
	}
	out, err := system.Run(30*time.Second, "", "gh", "pr", "list", "-R", m[1], "--head", branch,
		"--state", "all", "--limit", "20", "--json", "number,state,headRefOid")
	if err != nil {
		return nil, err
	}
	var found []struct {
		Number     int
		State      domain.PullRequestState
		HeadRefOid string
	}
	if err := json.Unmarshal([]byte(out), &found); err != nil {
		return nil, err
	}
	prs := make([]domain.PullRequest, len(found))
	for i, f := range found {
		prs[i] = domain.PullRequest{Number: f.Number, State: f.State, Head: f.HeadRefOid}
	}
	return prs, nil
}
