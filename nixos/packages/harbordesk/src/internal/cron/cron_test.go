package cron

import (
	"context"
	"testing"
	"time"
)

func TestNormalizeAndPreview(t *testing.T) {
	for _, expr := range []string{"off", "daily", "weekly"} {
		got, err := NormalizeSchedule(" " + expr + " ")
		if err != nil || got != expr {
			t.Fatalf("NormalizeSchedule(%q) = (%q, %v)", expr, got, err)
		}
	}
	got, err := NormalizeSchedule("  */15   *  *  *  1-5 ")
	if err != nil || got != "*/15 * * * 1-5" {
		t.Fatalf("normalize cron = (%q, %v)", got, err)
	}
	if _, err := NormalizeSchedule("invalid cron"); err == nil {
		t.Fatal("expected error for invalid cron expression")
	}

	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local)
	runs, err := Preview(context.Background(), "*/30 * * * *", base)
	if err != nil || len(runs) != 3 {
		t.Fatalf("Preview failed: %v, len=%d", err, len(runs))
	}
	next, err := NextRun("0 12 * * *", base)
	if err != nil || next == "" {
		t.Fatalf("NextRun failed: %q %v", next, err)
	}
}

func TestDueAndCronDue(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 5, 0, 0, time.Local)
	if Due("off", "", now) {
		t.Fatal("off should never be due")
	}
	if !Due("daily", now.Add(-25*time.Hour).Format(time.RFC3339), now) {
		t.Fatal("daily past 24h should be due")
	}
	if Due("daily", now.Add(-2*time.Hour).Format(time.RFC3339), now) {
		t.Fatal("daily within 24h should not be due")
	}
	if !CronDue("0 10 * * *", now.Add(-10*time.Minute).Format(time.RFC3339), now) {
		t.Fatal("missed cron within 15m lookback should be due")
	}
	if CronDue("0 10 * * *", now.Add(-2*time.Minute).Format(time.RFC3339), now) {
		t.Fatal("already-run cron should not fire again")
	}
}

func TestDomStarStepAndImpossibleDate(t *testing.T) {
	sched, err := parse("0 0 */2 * 1")
	if err != nil {
		t.Fatal(err)
	}
	if sched.domStar {
		t.Fatal("*/2 must not be treated as wildcard domStar")
	}
	// Monday Jan 5 is odd day (not matching */2) but matches dow=1 (Monday).
	// With OR semantics (neither dom nor dow is *), it must match.
	mon := time.Date(2026, 1, 5, 0, 0, 0, 0, time.Local)
	if !sched.matches(mon) {
		t.Fatalf("expected OR semantics for 0 0 */2 * 1 on %v", mon)
	}

	// Impossible date Feb 31 must return quickly with no runs.
	start := time.Now()
	runs, err := Preview(context.Background(), "0 0 31 2 *", time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local))
	if err != nil || len(runs) != 0 {
		t.Fatalf("impossible date Preview = (%v, %v)", runs, err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("impossible date Preview took too long: %v", time.Since(start))
	}
}
