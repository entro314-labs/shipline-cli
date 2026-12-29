package quiet

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnceAnswersTheFirstHookOfASession(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	if !Once(cache, "session-a", now) {
		t.Error("the first hook was silenced")
	}
	if Once(cache, "session-a", now.Add(time.Second)) {
		t.Error("a second hook of the same start spoke too")
	}
	if !Once(cache, "session-b", now) {
		t.Error("another session was silenced")
	}
	for range 2 {
		if !Once(cache, "", now) {
			t.Error("a session without an id was silenced")
		}
	}
}

func TestOnceSpeaksAgainAtTheNextStartOfTheSession(t *testing.T) {
	cache := t.TempDir()
	if !Once(cache, "session-a", time.Now()) {
		t.Fatal("the first hook was silenced")
	}
	entries, err := os.ReadDir(filepath.Join(cache, "hooks"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v, err %v", entries, err)
	}
	// The same session starts again after a compaction, minutes later.
	earlier := time.Now().Add(-5 * time.Minute)
	if err := os.Chtimes(filepath.Join(cache, "hooks", entries[0].Name()), earlier, earlier); err != nil {
		t.Fatal(err)
	}
	if !Once(cache, "session-a", time.Now()) {
		t.Error("the note was not said again after a compaction")
	}
}
