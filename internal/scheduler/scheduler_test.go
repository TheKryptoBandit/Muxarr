package scheduler

import (
	"testing"
	"time"

	"github.com/muxarr/muxarr/internal/models"
)

func TestEvaluateScheduleOvernightAndThrottle(t *testing.T) {
	sched := models.ScheduleConfig{
		Enabled:  true,
		Timezone: "UTC",
		Windows: []models.ScheduleWindow{
			{DayOfWeek: -1, StartHour: 18, EndHour: 23, Mode: "paused"},
			{DayOfWeek: -1, StartHour: 23, EndHour: 6, Mode: "full"},
			{DayOfWeek: -1, StartHour: 6, EndHour: 18, Mode: "throttled", MaxWorkers: 2},
		},
	}

	// 20:00 UTC -> paused
	ps := evaluateSchedule(sched, time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC))
	if !ps.Paused {
		t.Fatalf("expected 20:00 to be paused, got %+v", ps)
	}

	// 02:00 UTC (overnight wrap 23->6) -> full speed
	ps = evaluateSchedule(sched, time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC))
	if ps.Paused || ps.MaxWorkers != 0 {
		t.Fatalf("expected 02:00 to be full speed, got %+v", ps)
	}

	// 12:00 UTC -> throttled to 2 workers
	ps = evaluateSchedule(sched, time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC))
	if ps.Paused || ps.MaxWorkers != 2 {
		t.Fatalf("expected 12:00 to be throttled (max 2), got %+v", ps)
	}
}
