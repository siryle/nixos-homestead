package stackpier

import (
	"context"
	"time"

	"harbordesk/internal/cron"
)

func previewCron(ctx context.Context, expr string, at time.Time) ([]string, error) {
	runs, err := cron.Preview(ctx, expr, at)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, bad(err.Error())
	}
	return runs, nil
}

func normalizeSchedule(s string) (string, error) {
	normalized, err := cron.NormalizeSchedule(s)
	if err != nil {
		return "", bad(err.Error())
	}
	return normalized, nil
}

func cronDue(expr, last string, at time.Time) bool {
	return cron.CronDue(expr, last, at)
}

func NormalizeSchedule(s string) (string, error) {
	return normalizeSchedule(s)
}

func NextCronRun(expr string, at time.Time) (string, error) {
	return cron.NextRun(expr, at)
}
