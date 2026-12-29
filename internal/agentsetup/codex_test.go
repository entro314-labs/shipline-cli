package agentsetup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// skills makes a skills folder holding the skills named.
func skills(t *testing.T, dir string, names ...string) string {
	t.Helper()
	for _, name := range names {
		write(t, filepath.Join(dir, name, "SKILL.md"), "---\nname: "+name+"\n---\n")
	}
	return dir
}

const mixed = `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[
  {"type":"command","command":"echo mine","timeout":5},
  {"type":"command","command":"shipline hook session-start 2>/dev/null || true","timeout":5}]}],
 "Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`

func TestRemoveHookLeavesACommandBesideIt(t *testing.T) {
	out, changed, err := RemoveHook([]byte(mixed))
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if text := string(out); !strings.Contains(text, "echo mine") || !strings.Contains(text, "say done") || strings.Contains(text, hookMark) {
		t.Errorf("got %s", text)
	}
	// Alone in its entry, the entry goes with it.
	added, _, err := AddHook(nil)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err = RemoveHook(added)
	if err != nil || strings.Contains(string(out), "SessionStart") {
		t.Errorf("got %s, err %v", out, err)
	}
}

func TestPluginEnabled(t *testing.T) {
	for config, want := range map[string]bool{
		"": false,
		"[plugins.\"shipline@shipline\"]\nenabled = true\n\n[mcp_servers.shipline]\nurl = \"x\"\n":   true,
		"[plugins.\"shipline@shipline\"]\nenabled = false\n":                                         false,
		"[plugins.\"vercel@official\"]\nenabled = true\n\n[marketplaces.shipline]\nsource = \"x\"\n": false,
		"[plugins.\"shipline@shipline\"]\n[plugins.\"other@x\"]\nenabled = false\n":                  true,
	} {
		if got := PluginEnabled(config); got != want {
			t.Errorf("%q: got %v, want %v", config, got, want)
		}
	}
}

func TestInstallChangesNothingWhenItCannotFinish(t *testing.T) {
	codex, home := t.TempDir(), t.TempDir()
	write(t, filepath.Join(codex, "config.toml"), "model = \"x\"\n")
	empty := filepath.Join(home, "not-skills")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(codex, "https://ship.example", empty, filepath.Join(home, ".agents", "skills")); err == nil {
		t.Fatal("a folder without skills was accepted")
	}
	if got := read(t, filepath.Join(codex, "config.toml")); got != "model = \"x\"\n" {
		t.Errorf("config.toml was changed: %q", got)
	}
	for _, name := range []string{"hooks.json", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(codex, name)); !os.IsNotExist(err) {
			t.Errorf("%s was written", name)
		}
	}
}

func TestApplyPutsBackWhatItWroteWhenALaterFileFails(t *testing.T) {
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "old"), filepath.Join(dir, "fresh")
	write(t, old, "before")
	files := []file{
		{path: old, before: []byte("before"), existed: true, after: []byte("after")},
		{path: fresh, after: []byte("new")},
		{path: filepath.Join(dir, "missing", "x"), after: []byte("never")},
	}
	if _, err := apply(files); err == nil {
		t.Fatal("writing into a missing folder worked")
	}
	if got := read(t, old); got != "before" {
		t.Errorf("the first file was left as %q", got)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Error("a file that did not exist before was left behind")
	}
}

func TestInstallAndUninstall(t *testing.T) {
	codex, home := t.TempDir(), t.TempDir()
	from := skills(t, filepath.Join(home, "plugin", "skills"), "shipline-add", "shipline-today")
	to := filepath.Join(home, ".agents", "skills")
	write(t, filepath.Join(codex, "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`)
	if _, err := Install(codex, "https://ship.example/", from, to); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, filepath.Join(codex, "hooks.json")), hookMark) ||
		!strings.Contains(read(t, filepath.Join(codex, "config.toml")), `url = "https://ship.example/mcp"`) ||
		!strings.Contains(read(t, filepath.Join(codex, "AGENTS.md")), "## Shipline") {
		t.Error("a part of the setup is missing")
	}
	if _, err := os.Stat(filepath.Join(to, "shipline-add", "SKILL.md")); err != nil {
		t.Errorf("the skill is not linked: %v", err)
	}
	// A second run changes nothing.
	before := read(t, filepath.Join(codex, "hooks.json"))
	if _, err := Install(codex, "https://ship.example/", from, to); err != nil || read(t, filepath.Join(codex, "hooks.json")) != before {
		t.Errorf("a second run changed hooks.json (err %v)", err)
	}
	if _, err := Uninstall(codex); err != nil {
		t.Fatal(err)
	}
	if hooks := read(t, filepath.Join(codex, "hooks.json")); strings.Contains(hooks, hookMark) || !strings.Contains(hooks, "say done") {
		t.Errorf("after removal: %s", hooks)
	}
	if strings.Contains(read(t, filepath.Join(codex, "config.toml")), "shipline") {
		t.Error("the MCP server is still there")
	}
}

func TestInstallLeavesTheHookToThePlugin(t *testing.T) {
	codex, home := t.TempDir(), t.TempDir()
	from := skills(t, filepath.Join(home, "plugin", "skills"), "shipline-add")
	write(t, filepath.Join(codex, "config.toml"), "[plugins.\"shipline@shipline\"]\nenabled = true\n")
	// An earlier setup added a hook of its own; with the plugin there, that makes two.
	doubled, _, err := AddHook(nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(codex, "hooks.json"), string(doubled))
	if _, err := Install(codex, "https://ship.example", from, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, filepath.Join(codex, "hooks.json")), hookMark) {
		t.Error("the second hook is still there")
	}
}

func TestLinkSkillsPrunesItsOwnStaleLinks(t *testing.T) {
	home := t.TempDir()
	from := skills(t, filepath.Join(home, "cache", "shipline", "0.4.0", "skills"), "shipline-add", "shipline-today")
	old := skills(t, filepath.Join(home, "cache", "shipline", "0.3.4", "skills"), "shipline-today")
	foreign := skills(t, filepath.Join(home, "other", "skills"), "lint")
	to := filepath.Join(home, ".agents", "skills")
	if err := os.MkdirAll(to, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"ship-today":     filepath.Join(from, "ship-today"),      // renamed: the link dangles
		"shipline-today": filepath.Join(old, "shipline-today"),   // an older copy of the plugin
		"lint":           filepath.Join(foreign, "lint"),         // someone else's
		"gone":           filepath.Join(home, "nowhere", "gone"), // dangling, and not ours
	} {
		if err := os.Symlink(target, filepath.Join(to, name)); err != nil {
			t.Fatal(err)
		}
	}
	linked, kept, pruned, err := LinkSkills(from, to)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(linked)
	slices.Sort(pruned)
	if !slices.Equal(linked, []string{"shipline-add", "shipline-today"}) || len(kept) != 0 || !slices.Equal(pruned, []string{"ship-today", "shipline-today"}) {
		t.Errorf("linked %v, kept %v, pruned %v", linked, kept, pruned)
	}
	if target, _ := os.Readlink(filepath.Join(to, "shipline-today")); target != filepath.Join(from, "shipline-today") {
		t.Errorf("shipline-today points at %s", target)
	}
	for _, name := range []string{"lint", "gone"} {
		if _, err := os.Lstat(filepath.Join(to, name)); err != nil {
			t.Errorf("%s, which is not Shipline's, was removed", name)
		}
	}
	// A second run finds nothing to do.
	linked, _, pruned, err = LinkSkills(from, to)
	if err != nil || len(linked)+len(pruned) != 0 {
		t.Errorf("a second run linked %v and pruned %v (err %v)", linked, pruned, err)
	}
}
