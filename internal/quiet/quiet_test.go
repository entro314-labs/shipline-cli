package quiet

import (
	"testing"
	"time"
)

var now = time.Date(2026, 11, 23, 13, 5, 0, 0, time.Local)

func TestUntil(t *testing.T) {
	for span, want := range map[string]time.Time{
		"2h":       now.Add(2 * time.Hour),
		"3d":       now.Add(72 * time.Hour),
		"1w":       now.Add(7 * 24 * time.Hour),
		"tomorrow": time.Date(2026, 11, 24, 0, 0, 0, 0, time.Local),
	} {
		got, err := Until(span, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: got %v, %v; want %v", span, got, err, want)
		}
	}
	for _, span := range []string{"", "h", "0h", "-1d", "soon", "3", "3w", "400h"} {
		if _, err := Until(span, now); err == nil {
			t.Errorf("%q: expected an error", span)
		}
	}
}

func TestNotesAreQuietUntilTheirTimeAndThenDropped(t *testing.T) {
	dir := t.TempDir()
	notes, err := Load(dir)
	if err != nil || len(notes) != 0 {
		t.Fatalf("a missing file: %v, %v", notes, err)
	}
	notes["toy"] = now.Add(time.Hour)
	notes["old"] = now.Add(-time.Hour)
	if err := Save(dir, notes, now); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Quiet("toy", now) || loaded.Quiet("toy", now.Add(2*time.Hour)) || loaded.Quiet("old", now) {
		t.Fatalf("got %v", loaded)
	}
	if _, kept := loaded["old"]; kept {
		t.Fatal("a passed entry was kept")
	}
}
