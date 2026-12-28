package domain

import (
	"fmt"
	"strings"
	"time"
)

// Count writes a number with its noun: "1 lane", "2 lanes".
func Count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func ago(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return Count(int(d.Hours()/24), "day")
	case d >= 2*time.Hour:
		return Count(int(d.Hours()), "hour")
	}
	return Count(max(0, int(d.Minutes())), "minute")
}

// SomeOf names up to three items and counts the rest.
func SomeOf(items []string) string {
	if len(items) <= 3 {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:3], ", "), len(items)-3)
}
