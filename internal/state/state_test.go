package state

import (
	"testing"
	"time"
)

func TestReminderUsesLocalReturnDay(t *testing.T) {
	until := "2026-01-05"
	s := State{Ships: []Ship{{Title: "Demo", Items: []Item{{Lane: "next", Text: "Later", SnoozedUntil: &until}, {Lane: "next", Text: "Ready"}}}}}
	for _, tc := range []struct {
		day  int
		want string
	}{{4, "Demo: Ready"}, {5, "Demo: Later"}, {6, "Demo: Later"}} {
		now := time.Date(2026, time.January, tc.day, 0, 1, 0, 0, time.Local)
		if got, ok := s.Reminder(now); !ok || got != tc.want {
			t.Errorf("day %d got %q, want %q", tc.day, got, tc.want)
		}
	}
}
