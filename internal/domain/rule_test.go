package domain

import (
	"strings"
	"testing"
)

func TestWithRule(t *testing.T) {
	for name, before := range map[string]string{"new file": "", "existing": "# Mine\n\nBe brief.\n"} {
		once, err := WithRule(before)
		if err != nil || !strings.HasPrefix(once, strings.TrimSpace(before)) || !strings.Contains(once, "lanes done") {
			t.Fatalf("%s: %q, %v", name, once, err)
		}
		if again, err := WithRule(once); err != nil || again != once {
			t.Errorf("%s: a second run changed it: %q, %v", name, again, err)
		}
	}
	old := "top\n<!-- lanes:start -->\nold rule\n" + ruleEnd + "\nbottom, no newline"
	got, err := WithRule(old)
	if err != nil || strings.Contains(got, "old rule") || !strings.HasPrefix(got, "top\n<!--") || !strings.HasSuffix(got, ruleEnd+"\nbottom, no newline") {
		t.Errorf("update: %q, %v", got, err)
	}
	for _, bad := range []string{"<!-- lanes:start -->\nmine", "mine\n" + ruleEnd, ruleEnd + "<!-- lanes:start -->"} {
		if got, err := WithRule(bad); err == nil {
			t.Errorf("%q became %q", bad, got)
		}
	}
}
