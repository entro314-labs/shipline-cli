package extract

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGeminiSessionsBelongToTheFolderTheirProjectRootNames(t *testing.T) {
	home := t.TempDir()
	tmp := filepath.Join(home, "tmp")
	put(t, filepath.Join(tmp, "boats", ".project_root"), "/code/boats\n")
	put(t, filepath.Join(tmp, "boats", "chats", "session-2026-12-01-a.jsonl"), "{}")
	put(t, filepath.Join(tmp, "boats", "chats", "session-2026-12-20-b.jsonl"), "{}")
	put(t, filepath.Join(tmp, "boats", "chats", "notes.txt"), "not a session")
	put(t, filepath.Join(tmp, "boats-docs", ".project_root"), "/code/boats-docs")
	put(t, filepath.Join(tmp, "boats-docs", "chats", "session-2026-12-02-c.jsonl"), "{}")
	put(t, filepath.Join(tmp, "elsewhere", ".project_root"), "/other/place")
	put(t, filepath.Join(tmp, "elsewhere", "chats", "session-2026-12-03-d.jsonl"), "{}")
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(tmp, "boats", "chats", "session-2026-12-01-a.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}
	found, err := GeminiSessions(home, []string{"/code/boats", "/code/boats-docs"})
	if err != nil {
		t.Fatal(err)
	}
	names := func(files []string) (out []string) {
		for _, file := range files {
			out = append(out, filepath.Base(file))
		}
		return out
	}
	if got := names(found["/code/boats"]); !slices.Equal(got, []string{"session-2026-12-20-b.jsonl", "session-2026-12-01-a.jsonl"}) {
		t.Errorf("boats: got %v", got)
	}
	if got := names(found["/code/boats-docs"]); !slices.Equal(got, []string{"session-2026-12-02-c.jsonl"}) {
		t.Errorf("boats-docs: got %v", got)
	}
	if len(found) != 2 {
		t.Errorf("a session outside the folders was kept: %v", found)
	}
}

func TestAntigravityTranscriptsBelongToTheFolderTheConversationWorkedIn(t *testing.T) {
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 is not installed")
	}
	home := t.TempDir()
	surface := filepath.Join(home, "antigravity-cli")
	if err := os.MkdirAll(surface, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `create table conversation_summaries (conversation_id text primary key, workspace_uris text not null, parent_conversation_id text not null default '');
insert into conversation_summaries values ('top', '["file:///code/boats"]', ''), ('child', '["file:///code/boats"]', 'top'),
  ('deep', '["file:///other","file:///code/kites/src"]', ''), ('gone', '["file:///code/boats"]', ''), ('away', '["file:///elsewhere"]', '');`
	if out, err := exec.Command(sqlite, filepath.Join(surface, "conversation_summaries.db"), script).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, id := range []string{"top", "child", "deep", "away"} {
		put(t, filepath.Join(surface, "brain", id, ".system_generated", "logs", "transcript.jsonl"), "{}")
	}
	found, skipped, err := AntigravityTranscripts(context.Background(), home, []string{"/code/boats", "/code/kites"})
	if err != nil || skipped != "" {
		t.Fatalf("skipped %q, err %v", skipped, err)
	}
	// A subagent's conversation is its parent's work, and one without a transcript has nothing to read.
	if got := found["/code/boats"]; len(got) != 1 || filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(got[0])))) != "top" {
		t.Errorf("boats: got %v", got)
	}
	if got := found["/code/kites"]; len(got) != 1 {
		t.Errorf("kites: got %v", got)
	}
	if len(found) != 2 {
		t.Errorf("got %v", found)
	}
}
