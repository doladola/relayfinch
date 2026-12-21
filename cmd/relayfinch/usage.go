package main

import (
	"strconv"
	"time"
)

type limits struct {
	Task  int64 `json:"task"`
	Daily int64 `json:"daily"`
}

func tokenLimit(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	require(err == nil && n >= 0, "invalid_token_limit")
	return n
}

func readLimits(q reader) limits {
	s := flag(q, "token_limits")
	if s == "" {
		return limits{}
	}
	m := unpack(s)
	return limits{tokenLimit(str(m, "task")), tokenLimit(str(m, "daily"))}
}

func dayStart() int64 { return time.Now().UTC().Truncate(24 * time.Hour).Unix() }

// Count active tasks too. Usage updates are snapshots, never additive deltas.
func dailyTokens(q reader) int64 {
	var n int64
	check(q.QueryRow(`SELECT coalesce(sum(json_extract(data,'$.Usage.totalTokens')),0)
 FROM tasks WHERE json_extract(data,'$.Created')>=?`, dayStart()).Scan(&n))
	return n
}

func (t *task) overBudget() bool {
	b := readLimits(db)
	total, ok := t.Usage["totalTokens"].(float64)
	if !ok {
		return false
	}
	if b.Task > 0 && int64(total) >= b.Task {
		return true
	}
	if b.Daily > 0 {
		t.save(false)
		return dailyTokens(db) >= b.Daily
	}
	return false
}

func usageReport(period string) obj {
	since := dayStart()
	switch period {
	case "", "day":
		period = "day"
	case "week":
		since -= 6 * 86400
	case "month":
		since -= 29 * 86400
	case "all":
		since = 0
	default:
		panic("invalid_period")
	}
	totals := obj{}
	unknown := 0
	count := 0
	durationCount := 0
	var durationTotal int64
	for _, m := range list(false) {
		created, _ := m["Created"].(float64)
		createdSeconds := int64(created)
		if createdSeconds < since {
			continue
		}
		count++
		usage := sub(m, "Usage")
		if usage["totalTokens"] == nil {
			unknown++
		}
		for k, v := range usage {
			if n, ok := v.(float64); ok {
				old, _ := totals[k].(float64)
				totals[k] = old + n
			}
		}
		if finished, ok := m["Finished"].(float64); createdSeconds > 0 && ok && int64(finished) >= createdSeconds {
			durationCount++
			durationTotal += int64(finished) - createdSeconds
		}
	}
	average := float64(0)
	if durationCount > 0 {
		average = float64(durationTotal) / float64(durationCount)
	}
	duration := obj{"count": durationCount, "total_seconds": durationTotal, "average_seconds": average}
	return obj{"period": period, "since": since, "tasks": count, "unknown": unknown, "known_usage": totals, "duration": duration, "limits": readLimits(db), "all_scopes_today": dailyTokens(db)}
}
