// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"textaday/internal/model"
)

func Due(spec model.StreamSpec, state model.StreamState, now time.Time, loc *time.Location) (bool, time.Time, error) {
	loc = scheduleLocation(spec, loc)
	hour, minute, err := parseClock(spec.Schedule.DailyAt)
	if err != nil {
		return false, time.Time{}, err
	}
	local := now.In(loc)
	planned := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if !state.LastRunAt.IsZero() {
		last := state.LastRunAt.In(loc)
		if sameDay(last, local) && !last.Before(planned) {
			return false, planned, nil
		}
	}
	return !local.Before(planned), planned, nil
}

func ScheduleDay(spec model.StreamSpec, now time.Time, loc *time.Location) string {
	return now.In(scheduleLocation(spec, loc)).Format("2006-01-02")
}

func scheduleLocation(spec model.StreamSpec, loc *time.Location) *time.Location {
	if loc == nil {
		loc = time.UTC
	}
	if spec.Schedule.Timezone != "" {
		if configured, err := time.LoadLocation(spec.Schedule.Timezone); err == nil {
			return configured
		}
	}
	return loc
}

func parseClock(value string) (int, int, error) {
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid clock %q", value)
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, fmt.Errorf("invalid hour in %q", value)
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("invalid minute in %q", value)
	}
	return hour, minute, nil
}

func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}
