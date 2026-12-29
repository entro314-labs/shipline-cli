package agentsetup

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallGeminiMergesAndUninstallTakesOutOnlyItsOwn(t *testing.T) {
	gemini, home := t.TempDir(), t.TempDir()
	from := skills(t, filepath.Join(home, "plugin", "skills"), "shipline-add")
	settings := filepath.Join(gemini, "settings.json")
	write(t, settings, `{"theme":"dark","mcpServers":{"other":{"command":"x"}},"hooks":{"BeforeTool":[{"hooks":[{"type":"command","command":"echo mine"}]}]}}`)
	if _, err := InstallGemini(gemini, from, filepath.Join(home, ".agents", "skills")); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Theme   string `json:"theme"`
		Servers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(read(t, settings)), &got); err != nil {
		t.Fatal(err)
	}
	start := got.Hooks["SessionStart"]
	if got.Theme != "dark" || got.Servers["other"].Command != "x" || got.Servers["shipline"].Command != "shipline" ||
		strings.Join(got.Servers["shipline"].Args, " ") != "mcp" || len(got.Hooks["BeforeTool"]) != 1 ||
		len(start) != 1 || !strings.Contains(start[0].Hooks[0].Command, "--format gemini") || start[0].Hooks[0].Timeout != 5000 {
		t.Errorf("got %s", read(t, settings))
	}
	// A second run changes nothing.
	before := read(t, settings)
	if _, err := InstallGemini(gemini, from, ""); err != nil || read(t, settings) != before {
		t.Errorf("a second run changed the settings (err %v)", err)
	}
	if _, err := UninstallGemini(gemini); err != nil {
		t.Fatal(err)
	}
	after := read(t, settings)
	if strings.Contains(after, "shipline") || !strings.Contains(after, "echo mine") || !strings.Contains(after, `"other"`) || !strings.Contains(after, "dark") {
		t.Errorf("after removal: %s", after)
	}
}

func TestGeminiLeavesAServerTheOwnerAddedUnderTheSameName(t *testing.T) {
	gemini, home := t.TempDir(), t.TempDir()
	from := skills(t, filepath.Join(home, "plugin", "skills"), "shipline-add")
	settings := filepath.Join(gemini, "settings.json")
	write(t, settings, `{"mcpServers":{"shipline":{"httpUrl":"https://ship.example/mcp"}}}`)
	if _, err := InstallGemini(gemini, from, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := UninstallGemini(gemini); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, settings), "https://ship.example/mcp") {
		t.Errorf("the owner's server is gone: %s", read(t, settings))
	}
}
