package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/entro314-labs/shipline-cli/internal/config"
	"github.com/entro314-labs/shipline-cli/internal/state"
)

func setup(t *testing.T) (root string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root = t.TempDir()
	if err := config.Save(config.Config{URL: "http://unused.invalid", Roots: []string{root}}); err != nil {
		t.Fatal(err)
	}
	product := "product"
	cache, _ := config.CacheDir()
	st := &state.State{
		Projects: []state.Project{{Slug: "app", Title: "App", Status: "active", Slot: &product, Folders: []string{"app"}}},
		Ships:    []state.Ship{{Slug: "app", Title: "App", Slot: "product", ShipLine: "A download link.", Items: []state.Item{{Lane: "next", Text: "Run it."}}}},
	}
	if err := state.Save(cache, st); err != nil {
		t.Fatal(err)
	}
	return root
}

func hook(t *testing.T, stdin string) (string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run([]string{"hook", "session-start"}, strings.NewReader(stdin), &out, &errOut)
	return out.String(), code
}

func TestHookPrintsTheWorkingStateInAnActiveFolder(t *testing.T) {
	root := setup(t)
	input, _ := json.Marshal(map[string]string{"cwd": filepath.Join(root, "app", "src")})
	out, code := hook(t, string(input))
	if code != 0 || !strings.Contains(out, "holds the product slot") || !strings.Contains(out, "1. Run it.") {
		t.Fatalf("code %d output:\n%s", code, out)
	}
}

func TestSnoozeNoteSilencesAnOffSlotFolderButNeverTheSlot(t *testing.T) {
	root := setup(t)
	for _, name := range []string{"app", "toy"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	in := func(name string) string {
		input, _ := json.Marshal(map[string]string{"cwd": filepath.Join(root, name)})
		out, code := hook(t, string(input))
		if code != 0 {
			t.Fatalf("code %d", code)
		}
		return out
	}
	snooze := func(args ...string) string {
		var out, errOut bytes.Buffer
		if code := run(append([]string{"snooze", "note"}, args...), strings.NewReader(""), &out, &errOut); code != 0 {
			t.Fatalf("code %d: %s", code, errOut.String())
		}
		return out.String()
	}
	if !strings.Contains(in("toy"), "is not a project in Shipline yet") {
		t.Fatal("no off-slot note to begin with")
	}
	snooze("1d", filepath.Join(root, "toy"))
	if out := in("toy"); out != "" {
		t.Fatalf("still said: %q", out)
	}
	snooze("1w", filepath.Join(root, "app"))
	if !strings.Contains(in("app"), "holds the product slot") {
		t.Fatal("the slot's own state was silenced")
	}
	snooze("off", filepath.Join(root, "toy"))
	if in("toy") == "" {
		t.Fatal("the note did not come back")
	}
}

func TestHookIsSilentOutsideTheRoots(t *testing.T) {
	setup(t)
	input, _ := json.Marshal(map[string]string{"cwd": os.TempDir()})
	if out, code := hook(t, string(input)); code != 0 || out != "" {
		t.Fatalf("code %d output %q", code, out)
	}
}

func TestHookNeverFailsASession(t *testing.T) {
	setup(t)
	out, code := hook(t, "not json")
	if code != 0 || !strings.HasPrefix(out, "Shipping: the session note could not be built") || strings.Count(out, "\n") != 1 {
		t.Fatalf("code %d output %q", code, out)
	}
}

func TestHookIsSilentBeforeTheFirstSync(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if out, code := hook(t, "{}"); code != 0 || out != "" {
		t.Fatalf("code %d output %q", code, out)
	}
}

func TestUnknownCommandIsAUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"frobnicate"}, strings.NewReader(""), &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "unknown command") {
		t.Fatalf("code %d stderr %q", code, errOut.String())
	}
}

func TestRootsAddListRemove(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if code := run([]string{"roots", "add", dir}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("add failed: %s", errOut.String())
	}
	out.Reset()
	run([]string{"roots"}, strings.NewReader(""), &out, &errOut)
	if strings.TrimSpace(out.String()) != dir {
		t.Fatalf("listed %q, want %q", out.String(), dir)
	}
	if code := run([]string{"roots", "add", filepath.Join(dir, "missing")}, strings.NewReader(""), &out, &errOut); code != 1 {
		t.Fatalf("adding a missing folder should fail, got %d", code)
	}
	run([]string{"roots", "remove", dir}, strings.NewReader(""), &out, &errOut)
	cfg, _ := config.Load()
	if len(cfg.Roots) != 0 {
		t.Fatalf("roots after remove: %v", cfg.Roots)
	}
}

// A stand-in for Codex: it answers like a session held to the schema, by writing its last
// message to the file named after --output-last-message, and records how it was started.
const fakeCodex = `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_CODEX_ARGS"
printf '%s\n' '{"type":"item.completed","item":{"type":"command_execution","command":"/bin/zsh -lc '"'"'nl -ba README.md'"'"'","exit_code":0}}'
printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":1200,"cached_input_tokens":0,"output_tokens":300,"reasoning_output_tokens":40}}'
out=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--output-last-message" ]; then out="$2"; fi
  shift
done
printf '%s' '{"items":[{"text":"Fix the crash on resume","kind":"bug","source":"docs/OPEN.md:12"},{"text":"","kind":"bug","source":"x"}],"report":"Two collected, one kept."}' > "$out"
`

func TestExtractWithCodexFetchesAndSendsForTheSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(home, ".agents", "skills", "ship-extract")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("# Ship extract\n\nCollect, check, propose.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// One Codex session of work in the project, and one of work elsewhere.
	day := filepath.Join(home, ".codex", "sessions", "2026", "11", "20")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(day, "rollout-2026-11-20T09-00-00-a.jsonl")
	meta, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"cwd": filepath.Join(root, "app")}})
	if err := os.WriteFile(mine, meta, 0o600); err != nil {
		t.Fatal(err)
	}
	other, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"cwd": "/elsewhere"}})
	if err := os.WriteFile(filepath.Join(day, "rollout-2026-11-20T10-00-00-b.jsonl"), other, 0o600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(fakeCodex), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_CODEX_ARGS", argsFile)

	var proposed []json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/state" {
			_ = json.NewEncoder(w).Encode(state.State{Projects: []state.Project{{Slug: "app", Title: "App", Status: "queue", Folders: []string{"app"}}}})
			return
		}
		var call struct {
			Op    string          `json:"op"`
			Input json.RawMessage `json:"input"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &call)
		switch call.Op {
		case "items.known":
			_, _ = w.Write([]byte(`{"result":{"items":[{"text":"Known one"}],"dismissed":[]}}`))
		case "inbox.propose":
			proposed = append(proposed, call.Input)
			_, _ = w.Write([]byte(`{"result":{"added":["Fix the crash on resume"],"skipped":[]}}`))
		default:
			http.Error(w, `{"error":"unexpected"}`, http.StatusBadRequest)
		}
	}))
	defer server.Close()
	if err := config.Save(config.Config{URL: server.URL, Token: "shd_test", Roots: []string{root}}); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"extract", "--with", "codex", "--dry-run", "app"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("dry run: code %d\n%s%s", code, out.String(), errOut.String())
	}
	if len(proposed) != 0 || !strings.Contains(out.String(), "would propose [bug] Fix the crash on resume (docs/OPEN.md:12)") {
		t.Fatalf("a dry run sent %d proposals; output:\n%s", len(proposed), out.String())
	}

	out.Reset()
	if code := run([]string{"extract", "--with", "codex", "app"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("code %d\n%s%s", code, out.String(), errOut.String())
	}
	for _, want := range []string{"Reading with Codex", "· Ran nl -ba README.md", "Used: 1.2K input tokens", "Two collected, one kept.", "1 findings were left out", "Added 1 to the inbox"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if len(proposed) != 1 || !strings.Contains(string(proposed[0]), `"slug":"app"`) || strings.Count(string(proposed[0]), `"text"`) != 1 {
		t.Fatalf("proposed = %s", proposed)
	}
	started, _ := os.ReadFile(argsFile)
	for _, want := range []string{"read-only", "--ephemeral", "--ignore-user-config", "Known one", mine, "Collect, check, propose."} {
		if !strings.Contains(string(started), want) {
			t.Errorf("codex was started without %q", want)
		}
	}
	if strings.Contains(string(started), "rollout-2026-11-20T10-00-00-b.jsonl") {
		t.Error("the session was handed a file of work elsewhere")
	}
}

func TestConfigExtractWith(t *testing.T) {
	setup(t)
	var out, errOut bytes.Buffer
	if code := run([]string{"config", "extract-with", "codex"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("code %d: %s", code, errOut.String())
	}
	if cfg, _ := config.Load(); cfg.ExtractWith != "codex" {
		t.Fatalf("ExtractWith = %q", cfg.ExtractWith)
	}
	if code := run([]string{"config", "extract-with", "gemini"}, strings.NewReader(""), &out, &errOut); code == 0 {
		t.Fatal("an unknown agent was saved")
	}
	run([]string{"config", "extract-with", "auto"}, strings.NewReader(""), &out, &errOut)
	if cfg, _ := config.Load(); cfg.ExtractWith != "" {
		t.Fatalf("auto left %q", cfg.ExtractWith)
	}
}

func TestSetupCodexMergesAndRemoves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	codex := filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", codex)
	var out, errOut bytes.Buffer
	if code := run([]string{"setup", "codex"}, strings.NewReader(""), &out, &errOut); code == 0 {
		t.Fatal("setup ran on a machine without Codex")
	}
	if err := os.MkdirAll(codex, 0o755); err != nil {
		t.Fatal(err)
	}
	theirs := map[string]string{
		"hooks.json":  `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"rex start"}]}]}}`,
		"config.toml": "model = \"x\"\n",
		"AGENTS.md":   "# Mine\n\nBe brief.\n",
	}
	for name, text := range theirs {
		if err := os.WriteFile(filepath.Join(codex, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	skills := filepath.Join(t.TempDir(), "skills")
	for _, name := range []string{"ship-today", "ship-extract"} {
		if err := os.MkdirAll(filepath.Join(skills, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(skills, name, "SKILL.md"), []byte("# x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(codex, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if code := run([]string{"setup", "codex", "--skills", skills}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("code %d: %s", code, errOut.String())
	}
	for name, want := range map[string][]string{
		"hooks.json":  {"rex start", "shipline hook session-start"},
		"config.toml": {"model = \"x\"", "[mcp_servers.shipline]", config.DefaultURL + "/mcp", "shipline mcp-headers"},
		"AGENTS.md":   {"# Mine", "Be brief.", "ship-today"},
	} {
		for _, text := range want {
			if !strings.Contains(read(name), text) {
				t.Errorf("%s lacks %q:\n%s", name, text, read(name))
			}
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "ship-today", "SKILL.md")); err != nil {
		t.Errorf("the skills were not linked: %v", err)
	}
	if !strings.Contains(out.String(), "/hooks") {
		t.Errorf("setup does not say the hook must be trusted:\n%s", out.String())
	}
	first := read("hooks.json") + read("config.toml") + read("AGENTS.md")
	out.Reset()
	if code := run([]string{"setup", "codex", "--skills", skills}, strings.NewReader(""), &out, &errOut); code != 0 || read("hooks.json")+read("config.toml")+read("AGENTS.md") != first {
		t.Fatalf("a second run changed something (code %d):\n%s", code, out.String())
	}
	if code := run([]string{"setup", "codex", "--remove"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("remove: code %d: %s", code, errOut.String())
	}
	if strings.Contains(read("hooks.json")+read("config.toml")+read("AGENTS.md"), "shipline") {
		t.Errorf("remove left something of Shipline's behind")
	}
	if !strings.Contains(read("hooks.json"), "rex start") || strings.TrimSpace(read("config.toml")) != `model = "x"` || !strings.Contains(read("AGENTS.md"), "Be brief.") {
		t.Errorf("remove took something of the owner's")
	}
}

// A stand-in for Claude Code whose account is at its limit: it says so and ends in an error.
const limitedClaude = `#!/bin/sh
echo started >> "$FAKE_CLAUDE_RUNS"
printf '%s\n' '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour"}}'
printf '%s\n' '{"type":"result","subtype":"error","is_error":true,"result":"You have hit your limit"}'
exit 1
`

func TestExtractStopsWhenTheUsageLimitIsReached(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	for _, name := range []string{"one", "two", "three"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	skill := filepath.Join(home, ".agents", "skills", "ship-extract")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("# Ship extract\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(limitedClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	runs := filepath.Join(t.TempDir(), "runs")
	t.Setenv("FAKE_CLAUDE_RUNS", runs)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(state.State{Projects: []state.Project{
			{Slug: "one", Title: "One", Status: "queue", Folders: []string{"one"}},
			{Slug: "two", Title: "Two", Status: "queue", Folders: []string{"two"}},
			{Slug: "three", Title: "Three", Status: "queue", Folders: []string{"three"}},
		}})
	}))
	defer server.Close()
	if err := config.Save(config.Config{URL: server.URL, Token: "shd_test", Roots: []string{root}}); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"extract", "--with", "claude"}, strings.NewReader(""), &out, &errOut); code == 0 {
		t.Fatalf("a run that hit the limit reported success:\n%s", out.String())
	}
	started, _ := os.ReadFile(runs)
	if strings.Count(string(started), "started") != 1 {
		t.Fatalf("it started %d sessions after the limit was reached:\n%s", strings.Count(string(started), "started"), out.String())
	}
	for _, want := range []string{"usage limit is reached", "Stopped here", "== One"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "== Two") {
		t.Errorf("the second project was started:\n%s", out.String())
	}
}
