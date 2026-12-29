package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/entro314-labs/shipline-cli/internal/config"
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

// says reports whether a section holds a finding with this text in it, and whether that one is fine.
func says(section Section, part string) (found, fine bool) {
	for _, finding := range section.Findings {
		if strings.Contains(finding.Text, part) {
			return true, finding.OK
		}
	}
	return false, false
}

func TestCodexWithTheHookTwiceIsAProblemWithAFix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	put(t, filepath.Join(home, ".codex", "config.toml"), "[plugins.\"shipline@shipline\"]\nenabled = true\n\n[mcp_servers.shipline]\nurl = \"x\"\n")
	put(t, filepath.Join(home, ".codex", "hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"shipline hook session-start"}]}]}}`)
	section := Agent("codex", home)
	if found, fine := says(section, "twice"); !found || fine {
		t.Errorf("got %+v", section.Findings)
	}
	if found, fine := says(section, "MCP server is in config.toml"); !found || !fine {
		t.Errorf("got %+v", section.Findings)
	}
}

func TestAnAgentThatIsNotThereIsNotAProblem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	for _, name := range Agents {
		for _, finding := range Agent(name, home).Findings {
			if !finding.OK {
				t.Errorf("%s: %+v", name, finding)
			}
		}
	}
}

func TestGeminiAndSkillLinks(t *testing.T) {
	home := t.TempDir()
	put(t, filepath.Join(home, ".gemini", "settings.json"), `{"mcpServers":{"shipline":{"command":"shipline","args":["mcp"]}}}`)
	put(t, filepath.Join(home, "plugin", "skills", "shipline-add", "SKILL.md"), "x")
	skills := filepath.Join(home, ".agents", "skills")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "plugin", "skills", "shipline-add"), filepath.Join(skills, "shipline-add")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "gone", "shipline-today"), filepath.Join(skills, "shipline-today")); err != nil {
		t.Fatal(err)
	}
	section := Agent("gemini", home)
	if found, fine := says(section, "No session hook"); !found || fine {
		t.Errorf("hook: %+v", section.Findings)
	}
	if found, fine := says(section, "MCP server is in settings.json"); !found || !fine {
		t.Errorf("server: %+v", section.Findings)
	}
	if found, fine := says(section, "lead nowhere: shipline-today"); !found || fine {
		t.Errorf("links: %+v", section.Findings)
	}
}

func TestCLISaysWhatIsMissing(t *testing.T) {
	cache := t.TempDir()
	section := CLI(config.Config{URL: "https://ship.example"}, cache, cache, time.Now(), nil)
	for _, part := range []string{"Not signed in", "No roots", "Nothing has been synced"} {
		if found, fine := says(section, part); !found || fine {
			t.Errorf("%s: %+v", part, section.Findings)
		}
	}
	put(t, filepath.Join(cache, "state.json"), `{"generatedAt":"`+time.Now().Format(time.RFC3339)+`","projects":[{"slug":"boats","title":"Boats","status":"queue","folders":["boats"]}],"ships":[]}`)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "boats"), 0o755); err != nil {
		t.Fatal(err)
	}
	section = CLI(config.Config{URL: "https://ship.example", Token: "t", Roots: []string{root}}, cache, filepath.Join(root, "boats"), time.Now(), func() error { return errors.New("401") })
	if found, fine := says(section, "did not accept the sign-in"); !found || fine {
		t.Errorf("sign-in: %+v", section.Findings)
	}
	if found, fine := says(section, "belongs to Boats (queue)"); !found || !fine {
		t.Errorf("folder: %+v", section.Findings)
	}
}
