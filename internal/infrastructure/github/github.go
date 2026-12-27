// Package github looks up pull requests with the gh command.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/1homsi/lanes/internal/domain"
	"github.com/1homsi/lanes/internal/infrastructure/system"
	"github.com/1homsi/lanes/internal/parallel"
)

// Branch is a local branch and the commit it's on, in a clone of the repository
// at a remote URL.
type Branch struct {
	Remote, Name, Commit string
}

// Answer is what GitHub said about one branch.
type Answer struct {
	PullRequests []domain.PullRequest
	Err          error
}

const perRequest = 10

var (
	repoURL      = regexp.MustCompile(`github[^:/]*[:/]+([^/]+)/([^/]+?)(\.git)?/?$`)
	githubDotCom = regexp.MustCompile(`(^|[@/])github\.com[:/]`)
	errNotGitHub = errors.New("not on GitHub")
	errNoAnswer  = errors.New("no answer from GitHub")
	httpClient   = &http.Client{Timeout: 30 * time.Second}
)

var ghToken = sync.OnceValue(func() string {
	for _, env := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if tok := strings.TrimSpace(os.Getenv(env)); tok != "" {
			return tok
		}
	}
	out, err := system.Run(5*time.Second, "", "gh", "auth", "token")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
})

func allGithubCom(batch []Branch) bool {
	for _, b := range batch {
		if !githubDotCom.MatchString(b.Remote) {
			return false
		}
	}
	return true
}

func postGraphQL(token, q string) (string, error) {
	body, err := json.Marshal(struct {
		Query string `json:"query"`
	}{Query: q})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.github.com/graphql", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "lanes")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return string(raw), err
	}
	if resp.StatusCode >= 400 {
		return string(raw), fmt.Errorf("GitHub HTTP %d", resp.StatusCode)
	}
	return string(raw), nil
}

// PullRequests looks up many branches at once. Starting gh and connecting takes
// far longer than the lookup itself, so they share a few requests.
func PullRequests(branches []Branch) map[Branch]Answer {
	answers := make(map[Branch]Answer, len(branches))
	cache := loadMergedCache()
	var ask []Branch
	for _, b := range branches {
		if _, seen := answers[b]; seen {
			continue
		}
		if !repoURL.MatchString(b.Remote) {
			answers[b] = Answer{Err: errNotGitHub}
			continue
		}
		if prs, ok := cache[cacheKey(b)]; ok {
			answers[b] = Answer{PullRequests: prs}
			continue
		}
		answers[b] = Answer{Err: errNoAnswer}
		ask = append(ask, b)
	}
	if len(ask) == 0 {
		return answers
	}
	var batches [][]Branch
	for len(ask) > 0 {
		n := min(perRequest, len(ask))
		batches, ask = append(batches, ask[:n]), ask[n:]
	}
	token := ghToken()
	replies := make([][]Answer, len(batches))
	parallel.Do(len(batches), 8, func(i int) {
		q, layout := query(batches[i])
		var out string
		var err error
		if token != "" && allGithubCom(batches[i]) {
			out, err = postGraphQL(token, q)
		} else {
			// gh fails if any one repo can't be read, but still prints the rest.
			out, err = system.Run(30*time.Second, "", "gh", "api", "graphql", "-f", "query="+q)
		}
		replies[i] = parse(out, err, layout)
	})
	dirty := false
	for i, batch := range batches {
		for j, b := range batch {
			ans := replies[i][j]
			answers[b] = ans
			if cache != nil && isCacheableMerged(ans) {
				cache[cacheKey(b)] = ans.PullRequests
				dirty = true
			}
		}
	}
	if dirty {
		saveMergedCache(cache)
	}
	return answers
}

type repoKey struct{ owner, name string }

// queryLayout maps each branch index in a batch to its repo alias ("r0", ...)
// and per-branch alias suffix inside that repo.
type queryLayout struct {
	repoAlias []string
}

// query asks for pull requests by branch name and by commit, grouping branches
// from the same repository under a single repository(...) field.
func query(batch []Branch) (string, queryLayout) {
	var repos []repoKey
	byRepo := map[repoKey][]int{}
	for i, b := range batch {
		m := repoURL.FindStringSubmatch(b.Remote)
		rk := repoKey{m[1], m[2]}
		if _, seen := byRepo[rk]; !seen {
			repos = append(repos, rk)
		}
		byRepo[rk] = append(byRepo[rk], i)
	}
	layout := queryLayout{repoAlias: make([]string, len(batch))}
	var q strings.Builder
	q.WriteString("{")
	for ri, rk := range repos {
		alias := fmt.Sprintf("r%d", ri)
		fmt.Fprintf(&q, " %s: repository(owner: %s, name: %s) {", alias, quote(rk.owner), quote(rk.name))
		for _, bi := range byRepo[rk] {
			layout.repoAlias[bi] = alias
			b := batch[bi]
			fmt.Fprintf(&q, " p%d: pullRequests(headRefName: %s, first: 20, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { number state headRefOid } }"+
				" c%d: object(oid: %s) { ... on Commit { associatedPullRequests(first: 20) { nodes { number state headRefOid } } } }",
				bi, quote(b.Name), bi, quote(b.Commit))
		}
		q.WriteString(" }")
	}
	q.WriteString(" }")
	return q.String(), layout
}

// quote writes a GraphQL string, which has the same escapes as JSON.
func quote(s string) string {
	out, _ := json.Marshal(s) // a string always marshals
	return string(out)
}

// parse returns one answer per branch asked about. Anything missing from the
// reply is an error, never "no pull requests".
func parse(out string, failed error, layout queryLayout) []Answer {
	if failed == nil {
		failed = errNoAnswer
	}
	n := len(layout.repoAlias)
	answers := make([]Answer, n)
	type prNode struct {
		Number     int
		State      domain.PullRequestState
		HeadRefOid string
	}
	type prList struct {
		Nodes []prNode
	}
	type commitObj struct {
		AssociatedPullRequests prList
	}
	var reply struct {
		Data map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		reply.Data = nil
	}
	for i := range answers {
		repoFields := reply.Data[layout.repoAlias[i]]
		if repoFields == nil {
			answers[i].Err = failed
			continue
		}
		rawPRs, ok := repoFields[fmt.Sprintf("p%d", i)]
		if !ok || len(rawPRs) == 0 || string(rawPRs) == "null" {
			answers[i].Err = failed
			continue
		}
		var byName prList
		if err := json.Unmarshal(rawPRs, &byName); err != nil || byName.Nodes == nil {
			answers[i].Err = failed
			continue
		}
		var byCommit commitObj
		if rawObj := repoFields[fmt.Sprintf("c%d", i)]; len(rawObj) > 0 && string(rawObj) != "null" {
			_ = json.Unmarshal(rawObj, &byCommit)
		}
		seen := map[int]bool{}
		for _, pr := range append(byName.Nodes, byCommit.AssociatedPullRequests.Nodes...) {
			if seen[pr.Number] {
				continue
			}
			seen[pr.Number] = true
			answers[i].PullRequests = append(answers[i].PullRequests,
				domain.PullRequest{Number: pr.Number, State: pr.State, Head: pr.HeadRefOid})
		}
	}
	return answers
}
