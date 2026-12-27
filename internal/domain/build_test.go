package domain_test

import (
	"testing"
	"time"

	"github.com/1homsi/lanes/internal/domain"
)

func TestJudgeBuild(t *testing.T) {
	now := time.Now()
	rules := domain.Rules{BuildAfter: 72 * time.Hour}
	idle := domain.Build{Path: "/r/target", SizeKB: 10, LastUsed: now.Add(-73 * time.Hour)}
	with := func(change func(*domain.Build)) domain.Build { b := idle; change(&b); return b }
	for name, c := range map[string]struct {
		b       domain.Build
		running []string
		want    bool
	}{
		"idle":                    {idle, []string{"/r"}, true},
		"used lately":             {with(func(b *domain.Build) { b.LastUsed = now.Add(-71 * time.Hour) }), []string{}, false},
		"building":                {with(func(b *domain.Build) { b.Busy = true }), []string{}, false},
		"program running from it": {idle, []string{"/r/target/debug/server"}, false},
		"similar name":            {idle, []string{"/r/target2/x"}, true},
		"unknown programs":        {idle, nil, false},
		"only a finished app":     {with(func(b *domain.Build) { b.SizeKB = 0 }), []string{}, false},
	} {
		if got, note := rules.JudgeBuild(c.b, domain.Moment{Now: now, Running: c.running}); got != c.want {
			t.Errorf("%s: got %v (%s)", name, got, note)
		}
	}
}
