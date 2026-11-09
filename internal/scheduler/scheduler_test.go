// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package scheduler

import (
	"testing"
	"time"

	"textaday/internal/model"
)

func TestDueTriggersAfterScheduledTime(t *testing.T) {
	spec := model.StreamSpec{Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"}}
	state := model.StreamState{}
	due, planned, err := Due(spec, state, time.Date(2026, 7, 6, 9, 30, 0, 0, time.UTC), time.UTC)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if !due {
		t.Fatalf("expected stream to be due at planned time %s", planned)
	}
}

func TestDueSkipsIfAlreadyRunToday(t *testing.T) {
	now := time.Date(2026, 7, 6, 9, 30, 0, 0, time.UTC)
	spec := model.StreamSpec{Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"}}
	state := model.StreamState{LastRunAt: time.Date(2026, 7, 6, 9, 5, 0, 0, time.UTC)}
	due, _, err := Due(spec, state, now, time.UTC)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if due {
		t.Fatal("expected stream to be skipped after running today")
	}
}
