package extract

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadLogMovesTheMisplacedLogOnce(t *testing.T) {
	cache := t.TempDir()
	old := filepath.Join(cache, "shipline", "extract.json")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(`{"boats":{"at":"2026-12-01T10:00:00Z"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	log, err := LoadLog(cache)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC); !log["boats"].At.Equal(want) {
		t.Errorf("got %v, want %v", log["boats"].At, want)
	}
	if _, err := os.Stat(filepath.Join(cache, "extract.json")); err != nil {
		t.Errorf("the log is not where it belongs: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(old)); !os.IsNotExist(err) {
		t.Errorf("the nested folder is still there: %v", err)
	}
}

func TestLoadLogKeepsTheNewerLog(t *testing.T) {
	cache := t.TempDir()
	old := filepath.Join(cache, "shipline", "extract.json")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(`{"old":{"at":"2026-01-01T00:00:00Z"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveLog(cache, Log{"new": {At: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	log, err := LoadLog(cache)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := log["new"]; !has || len(log) != 1 {
		t.Errorf("got %v, want only the log already in place", log)
	}
}
