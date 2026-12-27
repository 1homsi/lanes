package github

import (
	"errors"
	"strings"
	"testing"

	"github.com/1homsi/lanes/internal/domain"
)

func TestQueryQuotesNames(t *testing.T) {
	q := query([]Branch{{"git@github.com:o/r.git", `a"b\c`}, {"https://github.com/o/r2", "x"}})
	for _, want := range []string{`b0: repository(owner: "o", name: "r")`, `headRefName: "a\"b\\c"`, `b1: repository(owner: "o", name: "r2")`} {
		if !strings.Contains(q, want) {
			t.Errorf("missing %s in %s", want, q)
		}
	}
}

func TestParse(t *testing.T) {
	out := `{"data":{"b0":{"pullRequests":{"nodes":[{"number":7,"state":"MERGED","headRefOid":"abc"}]}},"b1":null,"b2":{"pullRequests":{"nodes":[]}}}}`
	failed := errors.New("Could not resolve to a Repository")
	got := parse(out, failed, 4)
	if want := (domain.PullRequest{Number: 7, State: domain.Merged, Head: "abc"}); got[0].Err != nil || len(got[0].PullRequests) != 1 || got[0].PullRequests[0] != want {
		t.Errorf("b0: %+v", got[0])
	}
	if got[1].Err != failed || got[3].Err != failed {
		t.Errorf("unreadable repos must be errors: %+v %+v", got[1], got[3])
	}
	if got[2].Err != nil || len(got[2].PullRequests) != 0 {
		t.Errorf("b2: %+v", got[2])
	}
	for _, bad := range []string{"", "garbage", `{"data":null}`, `{"data":{"b0":{}}}`} {
		if parse(bad, nil, 1)[0].Err == nil {
			t.Errorf("%q taken as an answer", bad)
		}
	}
}

func TestOtherHostsAreNotAsked(t *testing.T) {
	b := Branch{"git@codeberg.org:o/r.git", "x"}
	if PullRequests([]Branch{b})[b].Err != errNotGitHub {
		t.Error("asked GitHub about another host")
	}
}
