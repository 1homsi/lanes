package github

import (
	"errors"
	"strings"
	"testing"

	"github.com/1homsi/lanes/internal/domain"
)

func TestQueryQuotesNamesAndGroupsByRepo(t *testing.T) {
	q, layout := query([]Branch{
		{"git@github.com:o/r.git", `a"b\c`, "abc"},
		{"https://github.com/o/r2", "x", "def"},
		{"git@github.com:o/r.git", "y", "ghi"},
	})
	for _, want := range []string{
		`r0: repository(owner: "o", name: "r")`,
		`p0: pullRequests(headRefName: "a\"b\\c"`,
		`c0: object(oid: "abc")`,
		`p2: pullRequests(headRefName: "y"`,
		`c2: object(oid: "ghi")`,
		`r1: repository(owner: "o", name: "r2")`,
		`p1: pullRequests(headRefName: "x"`,
		`c1: object(oid: "def")`,
	} {
		if !strings.Contains(q, want) {
			t.Errorf("missing %s in %s", want, q)
		}
	}
	if layout.repoAlias[0] != "r0" || layout.repoAlias[1] != "r1" || layout.repoAlias[2] != "r0" {
		t.Errorf("unexpected layout: %+v", layout)
	}
}

func TestParse(t *testing.T) {
	out := `{"data":{"r0":{"p0":{"nodes":[{"number":7,"state":"MERGED","headRefOid":"abc"}]},"p2":{"nodes":[]}},"r1":null}}`
	failed := errors.New("Could not resolve to a Repository")
	layout := queryLayout{repoAlias: []string{"r0", "r1", "r0", "r2"}}
	got := parse(out, failed, layout)
	if want := (domain.PullRequest{Number: 7, State: domain.Merged, Head: "abc"}); got[0].Err != nil || len(got[0].PullRequests) != 1 || got[0].PullRequests[0] != want {
		t.Errorf("b0: %+v", got[0])
	}
	if got[1].Err != failed || got[3].Err != failed {
		t.Errorf("unreadable repos must be errors: %+v %+v", got[1], got[3])
	}
	if got[2].Err != nil || len(got[2].PullRequests) != 0 {
		t.Errorf("b2: %+v", got[2])
	}
	one := queryLayout{repoAlias: []string{"r0"}}
	for _, bad := range []string{"", "garbage", `{"data":null}`, `{"data":{"r0":{}}}`} {
		if parse(bad, nil, one)[0].Err == nil {
			t.Errorf("%q taken as an answer", bad)
		}
	}
}

func TestOtherHostsAreNotAsked(t *testing.T) {
	b := Branch{"git@codeberg.org:o/r.git", "x", "abc"}
	if PullRequests([]Branch{b})[b].Err != errNotGitHub {
		t.Error("asked GitHub about another host")
	}
}

func TestParseFindsPullRequestsByCommit(t *testing.T) {
	const pr = `{"number":6,"state":"MERGED","headRefOid":"abc"}`
	one := queryLayout{repoAlias: []string{"r0"}}
	for name, out := range map[string]string{
		"pushed under another name": `{"data":{"r0":{"p0":{"nodes":[]},"c0":{"associatedPullRequests":{"nodes":[` + pr + `]}}}}}`,
		"found both ways":           `{"data":{"r0":{"p0":{"nodes":[` + pr + `]},"c0":{"associatedPullRequests":{"nodes":[` + pr + `]}}}}}`,
		"commit never pushed":       `{"data":{"r0":{"p0":{"nodes":[` + pr + `]},"c0":null}}}`,
	} {
		got := parse(out, nil, one)[0]
		if got.Err != nil || len(got.PullRequests) != 1 || got.PullRequests[0].Number != 6 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestMergedCacheEligibility(t *testing.T) {
	if !isCacheableMerged(Answer{PullRequests: []domain.PullRequest{{Number: 1, State: domain.Merged, Head: "abc"}}}) {
		t.Error("merged PR should be cacheable")
	}
	if isCacheableMerged(Answer{PullRequests: []domain.PullRequest{{Number: 1, State: domain.Merged}, {Number: 2, State: domain.Open}}}) {
		t.Error("open PR must not be cached")
	}
	if isCacheableMerged(Answer{PullRequests: []domain.PullRequest{{Number: 1, State: domain.Closed}}}) {
		t.Error("closed PR must not be cached")
	}
	if isCacheableMerged(Answer{}) {
		t.Error("empty PR list must not be cached")
	}
	if isCacheableMerged(Answer{Err: errors.New("boom"), PullRequests: []domain.PullRequest{{Number: 1, State: domain.Merged}}}) {
		t.Error("error answer must not be cached")
	}
}
