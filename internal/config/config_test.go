package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNewMachine(t *testing.T) {
	first, err := NewMachine()
	if err != nil || len(first) != 16 {
		t.Fatalf("an id is sixteen hex digits, got %q %v", first, err)
	}
	if second, _ := NewMachine(); second == first {
		t.Fatalf("two computers got the same id %q", first)
	}
}

func TestSaveAndLoad(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	empty, err := Load()
	if err != nil || empty.URL != DefaultURL || empty.Token != "" {
		t.Fatalf("a missing config should be the default, got %+v %v", empty, err)
	}
	want := Config{URL: "http://localhost:3200", Token: "secret", Roots: []string{"/code"}, RemindAt: "13:00", Email: "a@example.invalid", Machine: "0123456789abcdef"}
	if err := Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v", got, err)
	}
	path, _ := Path()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the config holds a token and must be 0600, got %v %v", info.Mode().Perm(), err)
	}
}

func TestLoadRefusesBrokenJSON(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "shipline"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shipline", "config.json"), []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("broken JSON should be an error, not an empty config")
	}
}

func TestExpandHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got, _ := ExpandHome("~/code"); got != filepath.Join(home, "code") {
		t.Fatalf("got %s", got)
	}
	if got, _ := ExpandHome("/abs/~x"); got != "/abs/~x" {
		t.Fatalf("got %s", got)
	}
}
