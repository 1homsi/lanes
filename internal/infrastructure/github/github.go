// Package github looks up pull requests with the gh command.
package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/system"
	"github.com/1homsi/lanes/internal/parallel"
)

// Branch is a branch of the repository at a remote URL.
type Branch struct {
	Remote, Name string
}

// Answer is what GitHub said about one branch.
type Answer struct {
	PullRequests []domain.PullRequest
	Err          error
}

const perRequest = 100

var (
	repoURL      = regexp.MustCompile(`github[^:/]*[:/]+([^/]+)/([^/]+?)(\.git)?/?$`)
	errNotGitHub = errors.New("not on GitHub")
	errNoAnswer  = errors.New("no answer from GitHub")
)

// PullRequests looks up many branches at once. Starting gh and connecting takes
// far longer than the lookup itself, so they share a few requests.
func PullRequests(branches []Branch) map[Branch]Answer {
	answers := make(map[Branch]Answer, len(branches))
	var ask []Branch
	for _, b := range branches {
		if _, seen := answers[b]; seen {
			continue
		}
		if repoURL.MatchString(b.Remote) {
			answers[b] = Answer{Err: errNoAnswer}
			ask = append(ask, b)
		} else {
			answers[b] = Answer{Err: errNotGitHub}
		}
	}
	var batches [][]Branch
	for len(ask) > 0 {
		n := min(perRequest, len(ask))
		batches, ask = append(batches, ask[:n]), ask[n:]
	}
	replies := make([][]Answer, len(batches))
	parallel.Do(len(batches), 8, func(i int) {
		// gh fails if any one repo can't be read, but still prints the rest.
		out, err := system.Run(30*time.Second, "", "gh", "api", "graphql", "-f", "query="+query(batches[i]))
		replies[i] = parse(out, err, len(batches[i]))
	})
	for i, batch := range batches {
		for j, b := range batch {
			answers[b] = replies[i][j]
		}
	}
	return answers
}

func query(batch []Branch) string {
	var q strings.Builder
	q.WriteString("{")
	for i, b := range batch {
		m := repoURL.FindStringSubmatch(b.Remote)
		fmt.Fprintf(&q, " b%d: repository(owner: %s, name: %s) { pullRequests(headRefName: %s, first: 20, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { number state headRefOid } } }",
			i, quote(m[1]), quote(m[2]), quote(b.Name))
	}
	q.WriteString(" }")
	return q.String()
}

// quote writes a GraphQL string, which has the same escapes as JSON.
func quote(s string) string {
	out, _ := json.Marshal(s) // a string always marshals
	return string(out)
}

// parse returns one answer per branch asked about. Anything missing from the
// reply is an error, never "no pull requests".
func parse(out string, failed error, n int) []Answer {
	if failed == nil {
		failed = errNoAnswer
	}
	answers := make([]Answer, n)
	var reply struct {
		Data map[string]*struct {
			PullRequests *struct {
				Nodes []struct {
					Number     int
					State      domain.PullRequestState
					HeadRefOid string
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		reply.Data = nil
	}
	for i := range answers {
		repo := reply.Data[fmt.Sprintf("b%d", i)]
		if repo == nil || repo.PullRequests == nil {
			answers[i].Err = failed
			continue
		}
		for _, pr := range repo.PullRequests.Nodes {
			answers[i].PullRequests = append(answers[i].PullRequests,
				domain.PullRequest{Number: pr.Number, State: pr.State, Head: pr.HeadRefOid})
		}
	}
	return answers
}
