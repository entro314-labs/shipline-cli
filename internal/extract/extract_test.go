package extract

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestEncode(t *testing.T) {
	got := Encode("/Users/ada/My-Projects/ship_line.app")
	if want := "-Users-ada-My-Projects-ship-line-app"; got != want {
		t.Fatalf("Encode = %q, want %q", got, want)
	}
}

func TestTranscriptDirs(t *testing.T) {
	all := []string{"/p/kite", "/p/kite-docs", "/p/boats"}
	entries := []string{
		"-p-kite",
		"-p-kite-apps-web",
		"-p-kite-docs",
		"-p-kite-docs-site",
		"-p-boats",
		"-p-other",
		"-p-kiteish",
	}
	got := TranscriptDirs(entries, all, []string{"/p/kite"})
	want := []string{"-p-kite", "-p-kite-apps-web"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TranscriptDirs = %v, want %v", got, want)
	}
	both := TranscriptDirs(entries, all, []string{"/p/kite", "/p/kite-docs"})
	if len(both) != 4 {
		t.Fatalf("a project with both folders gets %v, want four entries", both)
	}
}

func TestArgs(t *testing.T) {
	job := Job{Slug: "boats", Title: "Boats", Folders: []string{"/p/boats", "/p/boats-site"}, Transcripts: []string{"/c/-p-boats"}}
	live := Args(job, "Collect, check, propose.", false)
	joined := strings.Join(live, " ")
	for _, want := range []string{"--print", "slug boats", "Collect, check, propose.", "inbox.propose", "--add-dir /p/boats-site /c/-p-boats", "--permission-mode dontAsk", "--strict-mcp-config", "--tools Read,Glob,Grep,Bash", "--output-format stream-json --verbose"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Args lacks %q in %q", want, joined)
		}
	}
	// No settings file is loaded: the value after --setting-sources is empty.
	if at := slices.Index(live, "--setting-sources"); at < 0 || live[at+1] != "" {
		t.Errorf("the session would load the owner's settings: %v", live)
	}
	value := func(args []string, flag string) string { return args[slices.Index(args, flag)+1] }
	for _, never := range []string{"Write", "Edit", "WebFetch", "WebSearch", "Skill", "git push", "curl"} {
		if strings.Contains(value(live, "--allowedTools"), never) || strings.Contains(value(live, "--tools"), never) {
			t.Errorf("the session is given %q", never)
		}
	}
	dry := Args(job, "Collect, check, propose.", true)
	// The dry run is held to its word by the tools it is given, not by the prompt alone.
	if strings.Contains(value(dry, "--allowedTools"), "inbox.propose") {
		t.Errorf("a dry run may not propose: %q", value(dry, "--allowedTools"))
	}
	if !strings.Contains(dry[1], "dry run") {
		t.Errorf("the dry-run prompt does not say so: %q", dry[1])
	}
	alone := Args(Job{Slug: "x", Title: "X", Folders: []string{"/p/x"}}, "s", false)
	if slices.Contains(alone, "--add-dir") {
		t.Errorf("one folder and no transcripts needs no --add-dir: %v", alone)
	}
}

func TestFindSkill(t *testing.T) {
	home := t.TempDir()
	if _, err := FindSkill(home); err == nil {
		t.Fatal("FindSkill found a skill that is not there")
	}
	dir := filepath.Join(home, ".claude", "skills", "ship-extract")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: ship-extract\ndescription: x\n---\n\n# Ship extract\n\nCollect.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := FindSkill(home)
	if err != nil || got != "# Ship extract\n\nCollect." {
		t.Fatalf("FindSkill = %q, %v", got, err)
	}
}

func TestFindAndChoose(t *testing.T) {
	// The usual install places are left out, so the test is the same on a machine that has the tools.
	saved := systemDirs
	systemDirs = nil
	t.Cleanup(func() { systemDirs = saved })
	home := t.TempDir()
	missing := func(string) (string, error) { return "", errors.New("not found") }
	if _, err := Find(Claude, home, missing); err == nil {
		t.Fatal("Find found a claude that is not there")
	}
	if _, _, err := Choose("", home, missing); err == nil {
		t.Fatal("Choose found an agent on a machine without one")
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	install := func(name string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Codex alone is used without being asked for: there is nothing else to read with.
	install("codex")
	if runner, path, err := Choose("", home, missing); err != nil || runner != Codex || path != filepath.Join(bin, "codex") {
		t.Fatalf("Choose = %q, %q, %v", runner, path, err)
	}
	// With both, it stays with Claude Code unless the owner says otherwise.
	install("claude")
	if runner, path, err := Choose("", home, missing); err != nil || runner != Claude || path != filepath.Join(bin, "claude") {
		t.Fatalf("Choose = %q, %q, %v", runner, path, err)
	}
	if runner, _, err := Choose("codex", home, missing); err != nil || runner != Codex {
		t.Fatalf("Choose ignored the owner's choice: %q, %v", runner, err)
	}
	if _, _, err := Choose("gemini", home, missing); err == nil {
		t.Fatal("Choose took an agent it does not know")
	}
	onPath := func(string) (string, error) { return "/somewhere/claude", nil }
	if got, _ := Find(Claude, home, onPath); got != "/somewhere/claude" {
		t.Fatalf("Find ignored the PATH: %q", got)
	}
}

func writeSession(t *testing.T, root, day, name, first string) string {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(day))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(first+"\n{\"type\":\"event_msg\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCodexSessions(t *testing.T) {
	root := t.TempDir()
	meta := func(cwd string) string {
		// The first record carries Codex's whole base instructions: far longer than a line a scanner takes.
		return `{"type":"session_meta","payload":{"cwd":"` + cwd + `","base_instructions":{"text":"` + strings.Repeat("x", 200_000) + `"}}}`
	}
	old := writeSession(t, root, "2026/11/19", "rollout-2026-11-19T09-00-00-a.jsonl", meta("/p/kite"))
	sub := writeSession(t, root, "2026/11/20", "rollout-2026-11-20T09-00-00-b.jsonl", meta("/p/kite/apps/web"))
	own := writeSession(t, root, "2026/11/20", "rollout-2026-11-20T10-00-00-c.jsonl", meta("/p/kite-docs"))
	writeSession(t, root, "2026/11/20", "rollout-2026-11-20T11-00-00-d.jsonl", meta("/elsewhere"))
	writeSession(t, root, "2026/11/20", "rollout-2026-11-20T12-00-00-e.jsonl", "not json")
	writeSession(t, root, "2026/08/01", "rollout-2026-08-01T12-00-00-f.jsonl.zst", "binary")

	found, compressed, err := CodexSessions(root, []string{"/p/kite", "/p/kite-docs"})
	if err != nil || compressed != 1 {
		t.Fatalf("CodexSessions: compressed %d, %v", compressed, err)
	}
	// A session in a subfolder belongs to the project; a folder whose name only starts the same does not.
	if got := found["/p/kite"]; !slices.Equal(got, []string{sub, old}) {
		t.Errorf("kite = %v", got)
	}
	if got := found["/p/kite-docs"]; !slices.Equal(got, []string{own}) {
		t.Errorf("kite-docs = %v", got)
	}
	if got := SessionsOf(found, []string{"/p/kite", "/p/kite-docs"}); !slices.Equal(got, []string{own, sub, old}) {
		t.Errorf("SessionsOf = %v", got)
	}
	if none, _, err := CodexSessions(filepath.Join(root, "absent"), []string{"/p"}); err != nil || len(none) != 0 {
		t.Fatalf("a machine without Codex has no sessions: %v, %v", none, err)
	}
	// The newest session counts as something that happened in the project.
	when := time.Date(2026, 11, 23, 10, 30, 0, 0, time.UTC)
	if err := os.Chtimes(sub, when, when); err != nil {
		t.Fatal(err)
	}
	if got := Newest(nil, []string{sub, filepath.Join(root, "gone")}); !got.Equal(when) {
		t.Fatalf("Newest = %v, want %v", got, when)
	}
}

func TestCodexSessionIsShutIn(t *testing.T) {
	job := Job{Slug: "boats", Title: "Boats", Folders: []string{"/p/boats"}, Sessions: []string{"/s/2026/11/20/rollout-a.jsonl", "/s/2026/11/20/rollout-b.jsonl"}}
	prompt := CodexPrompt(job, "Collect, check, propose.", `{"items":[{"text":"Known one"}]}`)
	for _, want := range []string{"slug boats", "Collect, check, propose.", "Do not run the shipline command", "Known one", "/s/2026/11/20/rollout-a.jsonl", "There are no Claude Code transcripts"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	args := CodexArgs(job, prompt, "/t/schema.json", "/t/out.json")
	joined := strings.Join(args, " ")
	for _, want := range []string{"exec --sandbox read-only", "--ephemeral", "--ignore-user-config", "--json", "--cd /p/boats", "--output-schema /t/schema.json", "--output-last-message /t/out.json"} {
		if !strings.Contains(joined, want) {
			t.Errorf("CodexArgs lacks %q", want)
		}
	}
	for _, never := range []string{"workspace-write", "danger-full-access", "--dangerously", "--full-auto"} {
		if strings.Contains(joined, never) {
			t.Errorf("the session is given %q", never)
		}
	}
	if !json.Valid([]byte(Schema)) {
		t.Fatal("the schema is not JSON")
	}
	// Claude Code reading Codex sessions is given the day folders that hold them, once each.
	claude := strings.Join(Args(job, "s", false), " ")
	if !strings.Contains(claude, "--add-dir /s/2026/11/20") || strings.Count(claude, "/s/2026/11/20 ") > 1 {
		t.Errorf("Args does not open the session folder once: %q", claude)
	}
}

func TestParseFindings(t *testing.T) {
	long := strings.Repeat("x", 501)
	findings, dropped, err := ParseFindings([]byte(`{"items":[
		{"text":" Fix the crash on resume ","kind":"bug","source":"docs/OPEN.md:12"},
		{"text":"","kind":"bug","source":"a"},
		{"text":"` + long + `","kind":"task","source":"a"},
		{"text":"A thing","kind":"idea","source":"a"},
		{"text":"No source","kind":"task","source":" "}
	],"report":" Four collected. "}`))
	if err != nil || dropped != 4 || findings.Report != "Four collected." {
		t.Fatalf("ParseFindings: dropped %d, report %q, %v", dropped, findings.Report, err)
	}
	if len(findings.Items) != 1 || findings.Items[0] != (Item{Text: "Fix the crash on resume", Kind: "bug", Source: "docs/OPEN.md:12"}) {
		t.Fatalf("items = %+v", findings.Items)
	}
	if _, _, err := ParseFindings([]byte("I found nothing.")); err == nil {
		t.Fatal("prose was taken for findings")
	}
	if empty, _, err := ParseFindings([]byte(`{"items":[],"report":""}`)); err != nil || len(empty.Items) != 0 {
		t.Fatalf("no findings is a valid answer: %+v, %v", empty, err)
	}
}

func TestLogAndNewest(t *testing.T) {
	cache := t.TempDir()
	log, err := LoadLog(cache)
	if err != nil || len(log) != 0 {
		t.Fatalf("a missing log should be empty: %v, %v", log, err)
	}
	when := time.Date(2026, 11, 23, 10, 30, 0, 0, time.UTC)
	log["boats"] = LogEntry{At: when, HeadSHAs: map[string]string{"/p/boats": "abc123"}}
	if err := SaveLog(cache, log); err != nil {
		t.Fatal(err)
	}
	again, err := LoadLog(cache)
	if err != nil || !again["boats"].At.Equal(when) || again["boats"].HeadSHAs["/p/boats"] != "abc123" {
		t.Fatalf("the log did not survive: %v, %v", again, err)
	}

	// Legacy extract.json stored bare RFC3339 timestamps per project.
	legacyCache := t.TempDir()
	legacyPath := logPath(legacyCache)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(`{"boats":"2026-11-23T10:30:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := LoadLog(legacyCache)
	if err != nil || !legacy["boats"].At.Equal(when) || len(legacy["boats"].HeadSHAs) != 0 {
		t.Fatalf("legacy log did not load: %v, %v", legacy, err)
	}

	dir := t.TempDir()
	if !Newest([]string{dir, filepath.Join(dir, "absent")}, nil).IsZero() {
		t.Fatal("an empty folder has no newest file")
	}
	file := filepath.Join(dir, "a.jsonl")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, when, when); err != nil {
		t.Fatal(err)
	}
	if got := Newest([]string{dir}, nil); !got.Equal(when) {
		t.Fatalf("Newest = %v, want %v", got, when)
	}
}

func TestIncrementalPromptAndSessionsSince(t *testing.T) {
	cutoff := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	job := Job{
		Slug:         "boats",
		Title:        "Boats",
		Folders:      []string{"/p/boats"},
		Cutoff:       cutoff,
		ChangedFiles: map[string][]string{"/p/boats": {"README.md", "src/app.ts"}},
	}
	prompt := Prompt(job, "Collect.", false)
	for _, want := range []string{"Incremental pass", "2026-11-20", "Files changed in /p/boats since the last scan:", "- README.md", "- src/app.ts"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("Prompt lacks %q in %q", want, prompt)
		}
	}
	codexPrompt := CodexPrompt(job, "Collect.", "{}")
	if !strings.Contains(codexPrompt, "Incremental pass") || !strings.Contains(codexPrompt, "- src/app.ts") {
		t.Errorf("CodexPrompt lacks incremental section: %q", codexPrompt)
	}

	dir := t.TempDir()
	older := filepath.Join(dir, "old.jsonl")
	newer := filepath.Join(dir, "new.jsonl")
	for _, f := range []string{older, newer} {
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Chtimes(older, cutoff.Add(-time.Hour), cutoff.Add(-time.Hour))
	_ = os.Chtimes(newer, cutoff.Add(time.Hour), cutoff.Add(time.Hour))
	if got := SessionsSince([]string{newer, older}, cutoff); !slices.Equal(got, []string{newer}) {
		t.Fatalf("SessionsSince = %v, want [%s]", got, newer)
	}
	if got := SessionsSince([]string{newer, older}, time.Time{}); !slices.Equal(got, []string{newer, older}) {
		t.Fatalf("SessionsSince(zero) = %v, want all", got)
	}
}

func TestClaudeStep(t *testing.T) {
	for line, want := range map[string]Step{
		`{"type":"system","subtype":"init","cwd":"/p"}`: {},
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"The README lists\na stub."},{"type":"tool_use","name":"Read","input":{"file_path":"/p/README.md"}},{"type":"tool_use","name":"Bash","input":{"command":"git log --oneline","description":"x"}}]}}`: {Line: "Thinking: The README lists a stub.\nRead /p/README.md\nBash git log --oneline"},
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Two found."}]}}`:     {},
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"1\t# Demo"}]}}`: {},
		`{"type":"result","subtype":"success","is_error":false,"result":"Two collected.","num_turns":7,"duration_ms":61500,"total_cost_usd":0.4131,"usage":{"input_tokens":40,"cache_creation_input_tokens":4000,"cache_read_input_tokens":90000,"output_tokens":2100}}`: {Final: "Two collected.", Used: "7 turns in 61 s, 94.0K input tokens (90.0K read from cache) and 2.1K output, $0.41"},
		`{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":"This command requires approval"}]}}`:                                                                                                                                      {Line: "  refused or failed: This command requires approval"},
		`{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":[{"type":"text","text":"File does not exist."}]}]}}`:                                                                                                                       {Line: "  refused or failed: File does not exist."},
		`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour"}}`:                                                                                                                                                                 {},
		`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour"}}`:                                                                                                                                                                {Limit: true, Line: "Claude's usage limit is reached (five hour)."},
		`not json`: {},
	} {
		if got := ClaudeStep([]byte(line)); got != want {
			t.Errorf("ClaudeStep(%s)\n got %+v\nwant %+v", line, got, want)
		}
	}
	if failed := ClaudeStep([]byte(`{"type":"result","is_error":true,"result":"Credit balance is too low"}`)); !failed.Failed || failed.Final == "" {
		t.Errorf("a failed session was not seen: %+v", failed)
	}
}

func TestCodexStep(t *testing.T) {
	for line, want := range map[string]Step{
		`{"type":"thread.started","thread_id":"t"}`: {},
		`{"type":"item.started","item":{"type":"command_execution","command":"/bin/zsh -lc 'nl -ba README.md'","exit_code":null}}`:               {},
		`{"type":"item.completed","item":{"type":"command_execution","command":"/opt/homebrew/bin/zsh -lc 'nl -ba README.md'","exit_code":0}}`:   {Line: "Ran nl -ba README.md"},
		`{"type":"item.completed","item":{"type":"command_execution","command":"/bin/zsh -lc \"curl -sS https://x\"","exit_code":6}}`:            {Line: "Ran curl -sS https://x (exit 6)"},
		`{"type":"item.completed","item":{"type":"reasoning","text":"Checking the stub\nagainst the code."}}`:                                    {Line: "Thinking: Checking the stub against the code."},
		`{"type":"item.completed","item":{"type":"agent_message","text":"I will read the docs first."}}`:                                         {Line: "Codex: I will read the docs first."},
		`{"type":"item.completed","item":{"type":"agent_message","text":"{\"items\":[],\"report\":\"None.\"}"}}`:                                 {},
		`{"type":"item.completed","item":{"type":"error","message":"a config warning"}}`:                                                         {},
		`{"type":"turn.completed","usage":{"input_tokens":72033,"cached_input_tokens":44032,"output_tokens":3485,"reasoning_output_tokens":93}}`: {Used: "72.0K input tokens (44.0K read from cache) and 3.5K output, 93 of it reasoning"},
	} {
		if got := CodexStep([]byte(line)); got != want {
			t.Errorf("CodexStep(%s)\n got %+v\nwant %+v", line, got, want)
		}
	}
}
