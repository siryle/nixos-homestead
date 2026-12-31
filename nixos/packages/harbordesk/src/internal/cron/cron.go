package cron

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type schedule struct {
	minute  uint64
	hour    uint32
	dom     uint32
	month   uint16
	dow     uint8
	domStar bool
	dowStar bool
}

// Preview computes up to 3 upcoming trigger timestamps formatted for display.
func Preview(ctx context.Context, expr string, at time.Time) ([]string, error) {
	stamps, err := upcoming(ctx, expr, at, 3)
	if err != nil {
		return nil, err
	}
	runs := make([]string, len(stamps))
	for i, t := range stamps {
		runs[i] = t.Format("2006-01-02 15:04 MST (UTC-07:00)")
	}
	return runs, nil
}

func NextTime(expr string, at time.Time) time.Time {
	t, _ := upcoming(context.Background(), expr, at, 1)
	if len(t) == 0 {
		return time.Time{}
	}
	return t[0]
}

func upcoming(ctx context.Context, expr string, at time.Time, count int) ([]time.Time, error) {
	if utf8.RuneCountInString(expr) > 128 {
		return nil, fmt.Errorf("Cron 表达式过长")
	}
	parsed, err := parse(expr)
	if err != nil {
		return nil, err
	}
	runs := []time.Time{}
	limit := at.In(time.Local).AddDate(4, 0, 0)
	candidate := at.In(time.Local).Truncate(time.Minute).Add(time.Minute)
	for candidate.Before(limit) && len(runs) < count {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if (parsed.month & (1 << uint(candidate.Month()))) == 0 {
			candidate = time.Date(candidate.Year(), candidate.Month()+1, 1, 0, 0, 0, 0, time.Local)
			continue
		}
		if !parsed.matchesDate(candidate) {
			candidate = time.Date(candidate.Year(), candidate.Month(), candidate.Day()+1, 0, 0, 0, 0, time.Local)
			continue
		}
		if (parsed.hour & (1 << uint(candidate.Hour()))) == 0 {
			next := time.Date(candidate.Year(), candidate.Month(), candidate.Day(), candidate.Hour()+1, 0, 0, 0, time.Local)
			if !next.After(candidate) {
				next = candidate.Add(time.Hour).Truncate(time.Hour)
			}
			candidate = next
			continue
		}
		if parsed.matches(candidate) {
			runs = append(runs, candidate)
		}
		candidate = candidate.Add(time.Minute)
	}
	return runs, nil
}

// NextRun returns the next trigger timestamp string for expr after at.
func NextRun(expr string, at time.Time) (string, error) {
	runs, err := Preview(context.Background(), expr, at)
	if err != nil {
		return "", err
	}
	if len(runs) == 0 {
		return "", nil
	}
	return runs[0], nil
}

// NormalizeSchedule validates and normalizes "off", "daily", "weekly", or a 5-field cron expression.
func NormalizeSchedule(s string) (string, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "off" || trimmed == "daily" || trimmed == "weekly" {
		return trimmed, nil
	}
	if utf8.RuneCountInString(trimmed) > 128 {
		return "", fmt.Errorf("Cron 表达式过长")
	}
	if _, err := parse(trimmed); err != nil {
		return "", err
	}
	return strings.Join(strings.Fields(trimmed), " "), nil
}

// Due reports whether a schedule ("off", "daily", "weekly", or 5-field cron) is due at the given time.
func Due(expr, last string, at time.Time) bool {
	if expr == "" || expr == "off" {
		return false
	}
	if expr != "daily" && expr != "weekly" {
		return CronDue(expr, last, at)
	}
	interval := 24 * time.Hour
	if expr == "weekly" {
		interval = 7 * 24 * time.Hour
	}
	previous, err := time.Parse(time.RFC3339, last)
	return err != nil || at.Sub(previous) >= interval
}

// CronDue reports whether a 5-field cron expression fired between last and at (up to 15m lookback).
func CronDue(expr, last string, at time.Time) bool {
	c, err := parse(expr)
	if err != nil {
		return false
	}
	atMin := at.In(time.Local).Truncate(time.Minute)
	if last == "" {
		return c.matches(atMin)
	}
	prev, err := time.Parse(time.RFC3339, last)
	if err != nil {
		return c.matches(atMin)
	}
	prevMin := prev.In(time.Local).Truncate(time.Minute)
	if !atMin.After(prevMin) {
		return false
	}
	cutoff := atMin.Add(-15 * time.Minute)
	for candidate := atMin; candidate.After(prevMin) && !candidate.Before(cutoff); candidate = candidate.Add(-time.Minute) {
		if c.matches(candidate) {
			return true
		}
	}
	return false
}

func parse(expr string) (schedule, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return schedule{}, fmt.Errorf("Cron 表达式必须包含 5 个字段（分 时 日 月 周）")
	}
	minute, _, err := parseField(fields[0], 0, 59, false)
	if err != nil {
		return schedule{}, fmt.Errorf("分钟字段不合法：%w", err)
	}
	hour, _, err := parseField(fields[1], 0, 23, false)
	if err != nil {
		return schedule{}, fmt.Errorf("小时字段不合法：%w", err)
	}
	dom, domStar, err := parseField(fields[2], 1, 31, false)
	if err != nil {
		return schedule{}, fmt.Errorf("日期字段不合法：%w", err)
	}
	month, _, err := parseField(fields[3], 1, 12, false)
	if err != nil {
		return schedule{}, fmt.Errorf("月份字段不合法：%w", err)
	}
	dow, dowStar, err := parseField(fields[4], 0, 7, true)
	if err != nil {
		return schedule{}, fmt.Errorf("星期字段不合法：%w", err)
	}
	return schedule{
		minute:  minute,
		hour:    uint32(hour),
		dom:     uint32(dom),
		month:   uint16(month),
		dow:     uint8(dow),
		domStar: domStar,
		dowStar: dowStar,
	}, nil
}

func parseField(field string, minVal, maxVal int, mapSevenToZero bool) (uint64, bool, error) {
	if field == "*" {
		var mask uint64
		for v := minVal; v <= maxVal; v++ {
			bit := v
			if mapSevenToZero && bit == 7 {
				bit = 0
			}
			mask |= 1 << uint(bit)
		}
		return mask, true, nil
	}
	var mask uint64
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return 0, false, fmt.Errorf("包含空项")
		}
		stepParts := strings.Split(part, "/")
		if len(stepParts) > 2 {
			return 0, false, fmt.Errorf("无效步长 %q", part)
		}
		step := 1
		if len(stepParts) == 2 {
			parsedStep, err := strconv.Atoi(stepParts[1])
			if err != nil || parsedStep < 1 {
				return 0, false, fmt.Errorf("无效步长 %q", part)
			}
			step = parsedStep
		}
		rangeExpr := stepParts[0]
		var start, end int
		if rangeExpr == "*" {
			start, end = minVal, maxVal
		} else if strings.Contains(rangeExpr, "-") {
			bounds := strings.Split(rangeExpr, "-")
			if len(bounds) != 2 {
				return 0, false, fmt.Errorf("无效范围 %q", part)
			}
			a, errA := strconv.Atoi(bounds[0])
			b, errB := strconv.Atoi(bounds[1])
			if errA != nil || errB != nil || a < minVal || b > maxVal || a > b {
				return 0, false, fmt.Errorf("范围超出 [%d, %d]：%q", minVal, maxVal, part)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(rangeExpr)
			if err != nil || v < minVal || v > maxVal {
				return 0, false, fmt.Errorf("数值超出 [%d, %d]：%q", minVal, maxVal, part)
			}
			start, end = v, v
			if len(stepParts) == 2 {
				end = maxVal
			}
		}
		for v := start; v <= end; v += step {
			bit := v
			if mapSevenToZero && bit == 7 {
				bit = 0
			}
			mask |= 1 << uint(bit)
		}
	}
	return mask, false, nil
}

func (c schedule) matchesDate(t time.Time) bool {
	domMatch := (c.dom & (1 << uint(t.Day()))) != 0
	dowMatch := (c.dow & (1 << uint(t.Weekday()))) != 0
	if !c.domStar && !c.dowStar {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

func (c schedule) matches(t time.Time) bool {
	if (c.minute&(1<<uint(t.Minute()))) == 0 ||
		(c.hour&(1<<uint(t.Hour()))) == 0 ||
		(c.month&(1<<uint(t.Month()))) == 0 {
		return false
	}
	return c.matchesDate(t)
}
