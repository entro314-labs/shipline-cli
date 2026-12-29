package extract

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestElsewhereTakesOverWhatAnotherComputerRead(t *testing.T) {
	sha := func(s string) *string { return &s }
	when := time.Date(2026, time.December, 20, 9, 0, 0, 0, time.UTC)
	cursors := []Cursor{
		{Source: "local:boats", SHA: sha("aaa1111"), At: when},
		{Source: "local:boats-docs", SHA: sha("bbb2222"), At: when.Add(-time.Hour)},
		{Source: "local:gone", SHA: sha("ccc3333"), At: when.Add(time.Hour)},
		{Source: "local:unknown-commit", SHA: sha("ddd4444"), At: when.Add(2 * time.Hour)},
		{Source: "github:me/boats", SHA: sha("eee5555"), At: when.Add(3 * time.Hour)},
	}
	paths := map[string]string{"boats": "/code/boats", "boats-docs": "/code/boats-docs", "unknown-commit": "/code/u"}
	heads := map[string]string{"/code/boats": "fff9999", "/code/boats-docs": "bbb2222abcdef", "/code/u": "123"}
	changed := func(folder, sha string) []string {
		if folder == "/code/boats" && sha == "aaa1111" {
			return []string{"README.md", "docs/OPEN.md"}
		}
		return nil
	}
	at, files, unchanged, ok := Elsewhere(cursors, []string{"boats", "boats-docs", "gone", "unknown-commit"}, paths, heads, changed)
	if !ok || !at.Equal(when) {
		t.Errorf("at %v, ok %v", at, ok)
	}
	if !slices.Equal(files["/code/boats"], []string{"README.md", "docs/OPEN.md"}) || len(files) != 1 {
		t.Errorf("files %v", files)
	}
	if !slices.Equal(unchanged, []string{"/code/boats-docs"}) {
		t.Errorf("unchanged %v", unchanged)
	}
	if _, _, _, ok := Elsewhere(nil, []string{"boats"}, paths, heads, changed); ok {
		t.Error("nothing was read elsewhere, and something was taken over")
	}
}

func TestPromptSaysWhatAnotherComputerRead(t *testing.T) {
	job := Job{
		Slug: "boats", Title: "Boats", Folders: []string{"/code/boats", "/code/boats-docs"},
		Elsewhere:    time.Date(2026, time.December, 20, 9, 0, 0, 0, time.UTC),
		ChangedFiles: map[string][]string{"/code/boats": {"README.md"}},
		Unchanged:    []string{"/code/boats-docs"},
	}
	prompt := Prompt(job, "skill", false)
	for _, want := range []string{"Another computer", "2026-12-20", "Nothing changed in /code/boats-docs", "Files changed in /code/boats since then:\n- README.md", "as on a first pass"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "Incremental pass") {
		t.Error("a first pass on this computer is called incremental")
	}
}
