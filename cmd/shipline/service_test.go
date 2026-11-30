package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Homebrew links bin/shipline to a folder named after the version and removes that folder at the
// next upgrade. A service that runs the folder's path stops then, without a word.
func TestServiceBinary(t *testing.T) {
	root := t.TempDir()
	versioned := filepath.Join(root, "Caskroom", "shipline", "0.4.0", "shipline")
	linked := filepath.Join(root, "bin", "shipline")
	other := filepath.Join(root, "other", "shipline")
	for _, path := range []string{versioned, other} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(linked), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(versioned, linked); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(versioned)
	if err != nil {
		t.Fatal(err)
	}
	finds := func(path string) func(string) (string, error) {
		return func(string) (string, error) { return path, nil }
	}
	missing := func(string) (string, error) { return "", errors.New("not found") }

	for _, c := range []struct {
		name       string
		executable string
		look       func(string) (string, error)
		want       string
	}{
		{"run through the link on the PATH, the service runs the link", linked, finds(linked), linked},
		{"run by its versioned path while the PATH has the link to it, the service runs the link", versioned, finds(linked), linked},
		{"another shipline on the PATH is not this one", versioned, finds(other), resolved},
		{"nothing on the PATH", linked, missing, resolved},
	} {
		if got := serviceBinary(c.executable, c.look); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
