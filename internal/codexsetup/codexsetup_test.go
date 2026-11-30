package codexsetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const theirs = `{"description":"mine","hooks":{"Stop":[{"hooks":[{"type":"command","command":"rex stop"}]}],"SessionStart":[{"hooks":[{"type":"command","command":"rex __internal session-start --agent codex","timeout":5}]}]}}`

func TestAddHookKeepsWhatIsThereAndRunsOnce(t *testing.T) {
	out, changed, err := AddHook([]byte(theirs))
	if err != nil || !changed {
		t.Fatalf("AddHook: changed %v, %v", changed, err)
	}
	for _, want := range []string{"rex stop", "rex __internal session-start --agent codex", `"description": "mine"`, "shipline hook session-start", "command -v shipline"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the file lost or lacks %q:\n%s", want, out)
		}
	}
	var parsed struct {
		Hooks map[string][]hookEntry `json:"hooks"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil || len(parsed.Hooks["SessionStart"]) != 2 {
		t.Fatalf("SessionStart = %+v, %v", parsed.Hooks["SessionStart"], err)
	}
	again, changed, err := AddHook(out)
	if err != nil || changed || string(again) != string(out) {
		t.Fatalf("a second run changed the file: %v, %v", changed, err)
	}
	back, changed, err := RemoveHook(out)
	if err != nil || !changed || strings.Contains(string(back), "shipline") || !strings.Contains(string(back), "rex __internal") {
		t.Fatalf("RemoveHook: %v, %v\n%s", changed, err, back)
	}
}

func TestAddHookToNoFileAndRefusesABrokenOne(t *testing.T) {
	out, changed, err := AddHook(nil)
	if err != nil || !changed || !strings.Contains(string(out), "startup|resume|clear|compact") {
		t.Fatalf("AddHook(nil): %v, %v\n%s", changed, err, out)
	}
	alone, _, _ := RemoveHook(out)
	if strings.Contains(string(alone), "SessionStart") {
		t.Errorf("an empty event was left behind: %s", alone)
	}
	for _, broken := range []string{"{not json", `{"hooks":[1,2]}`} {
		if _, _, err := AddHook([]byte(broken)); err == nil {
			t.Errorf("a broken file was rewritten: %q", broken)
		}
	}
}

func TestRegion(t *testing.T) {
	text := "model = \"x\"\n\n[mcp_servers.other]\nurl = \"https://other\""
	out, changed, err := TOML.Put(text, MCP("https://ship.example/"))
	if err != nil || !changed || !strings.HasPrefix(out, text) || !strings.Contains(out, `url = "https://ship.example/mcp"`) || !strings.Contains(out, `http_headers_helper = "shipline mcp-headers"`) {
		t.Fatalf("Put: %v, %v\n%s", changed, err, out)
	}
	if again, changed, _ := TOML.Put(out, MCP("https://ship.example")); changed || again != out {
		t.Fatal("a second Put changed the file")
	}
	moved, changed, _ := TOML.Put(out, MCP("https://other.example"))
	if !changed || strings.Contains(moved, "ship.example") || strings.Count(moved, TOML.Begin) != 1 {
		t.Fatalf("Put did not replace its own region:\n%s", moved)
	}
	back, changed, err := TOML.Cut(out)
	if err != nil || !changed || strings.TrimSpace(back) != strings.TrimSpace(text) {
		t.Fatalf("Cut: %v, %v\n%q", changed, err, back)
	}
	if _, _, err := Markdown.Put("notes\n"+Markdown.Begin+"\nhalf", Note); err == nil {
		t.Fatal("a region without its end was rewritten")
	}
	if fresh, _, _ := Markdown.Put("", Note); !strings.HasPrefix(fresh, Markdown.Begin) || !strings.Contains(fresh, "ship-today") {
		t.Fatalf("Put into an empty file:\n%s", fresh)
	}
}

func TestWriteFileKeepsTheMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(data) != "new" || info.Mode().Perm() != 0o644 {
		t.Fatalf("%q, mode %v", data, info.Mode().Perm())
	}
}

func TestLinkSkills(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "skills")
	for _, name := range []string{"ship-today", "handoff"} {
		if err := os.MkdirAll(filepath.Join(from, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(from, name, "SKILL.md"), []byte("# x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(from, "not-a-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Something of the owner's with the same name is never replaced.
	if err := os.MkdirAll(filepath.Join(to, "handoff"), 0o755); err != nil {
		t.Fatal(err)
	}
	linked, kept, err := LinkSkills(from, to)
	if err != nil || strings.Join(linked, ",") != "ship-today" || strings.Join(kept, ",") != "handoff" {
		t.Fatalf("linked %v, kept %v, %v", linked, kept, err)
	}
	if _, err := os.Stat(filepath.Join(to, "ship-today", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if linked, kept, _ := LinkSkills(from, to); len(linked) != 0 || len(kept) != 1 {
		t.Fatalf("a second run: linked %v, kept %v", linked, kept)
	}
}
