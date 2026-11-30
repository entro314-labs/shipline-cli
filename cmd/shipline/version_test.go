package main

import (
	"runtime/debug"
	"testing"
)

func TestVersionOf(t *testing.T) {
	at := func(module string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Version: module}}
	}
	for _, c := range []struct {
		name string
		set  string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"a release build says what it was built as", "0.4.0", at("v9.9.9"), true, "0.4.0"},
		{"go install at a tag takes the module's version", "dev", at("v0.4.0"), true, "0.4.0"},
		{"a build from a working folder stays dev", "dev", at("(devel)"), true, "dev"},
		{"a module without a version stays dev", "dev", at(""), true, "dev"},
		{"no build information stays dev", "dev", nil, false, "dev"},
	} {
		if got := versionOf(c.set, c.info, c.ok); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
