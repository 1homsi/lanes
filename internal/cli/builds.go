package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/1homsi/lanes/internal/app"
	"github.com/1homsi/lanes/internal/domain"
)

func cleanBuilds(s *app.Service, scope app.Scope, opt options) error {
	idle, kept, failed, err := s.Builds(scope)
	if err != nil {
		return err
	}
	for _, err := range failed {
		fmt.Fprintln(os.Stderr, "couldn't check", err)
	}
	at := domain.Moment{Now: s.Now(), Running: []string{}}
	var total, left int64
	for _, b := range idle {
		_, note := s.Rules.JudgeBuild(b, at)
		fmt.Printf("  🧱 %8s  %s\n               %s\n", human(b.SizeKB), tilde(b.Path), note)
		total += b.SizeKB
	}
	for _, b := range kept {
		left += b.SizeKB
	}
	if len(kept) > 0 {
		defer fmt.Printf("%s kept (%s), in use or used in the last %s.\n",
			domain.Count(len(kept), "build folder"), human(left), days(s.Rules.BuildAfter))
	}
	if len(idle) == 0 {
		fmt.Println("No idle build folders.")
		return nil
	}
	folders := domain.Count(len(idle), "build folder")
	if opt.dryRun {
		fmt.Printf("\n%s ready to clear, up to %s\n", folders, human(total))
		return nil
	}
	if !opt.yes && !confirm(fmt.Sprintf("\nClear %s, up to %s? Each needs a full build next time. [y/N] ", folders, human(total))) {
		fmt.Println("Left everything alone.")
		return nil
	}
	var freed int64
	errs := 0
	for i, err := range s.ClearBuilds(idle) {
		if err != nil {
			errs++
			fmt.Printf("  kept %s: %v\n", tilde(idle[i].Path), err)
			continue
		}
		freed += idle[i].SizeKB
	}
	fmt.Printf("🧹 %s cleared, up to %s back\n", domain.Count(len(idle)-errs, "build folder"), human(freed))
	if errs > 0 {
		return fmt.Errorf("%s not cleared", domain.Count(errs, "build folder"))
	}
	return nil
}

func days(d time.Duration) string {
	if d%(24*time.Hour) == 0 {
		return domain.Count(int(d/(24*time.Hour)), "day")
	}
	return domain.Count(int(d.Hours()), "hour")
}
