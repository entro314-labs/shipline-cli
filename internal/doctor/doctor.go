// Package doctor looks at how this computer is connected to Shipline and says, line by line, what
// is in place and what is not: the sign-in, the roots, the cache, the skills, and each coding
// agent's hook, MCP server and plugin. It reads files and changes none.
package doctor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/entro314-labs/shipline-cli/internal/agentsetup"
	"github.com/entro314-labs/shipline-cli/internal/config"
	"github.com/entro314-labs/shipline-cli/internal/state"
)

// Finding is one thing looked at: whether it is as it should be, and what to do when it is not.
type Finding struct {
	OK   bool
	Text string
	// Fix is the command or the step that puts it right; empty when nothing is wrong.
	Fix string
}

// Section is the findings about one thing: the CLI itself, or one agent.
type Section struct {
	Title    string
	Findings []Finding
}

func ok(text string) Finding           { return Finding{OK: true, Text: text} }
func problem(text, fix string) Finding { return Finding{Text: text, Fix: fix} }

// Agents are the coding agents the doctor knows, in the order it reports them.
var Agents = []string{"claude", "codex", "agy", "gemini"}

// hookMark is how Shipline's session hook is recognised in any agent's settings.
const hookMark = "shipline hook session-start"

func read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// CLI reports on the CLI itself: the sign-in, the roots, the cached state, and which project the
// folder dir belongs to. reach asks the instance whether the sign-in is accepted; it is passed in
// so the rest can be checked without a network.
func CLI(cfg config.Config, cacheDir, dir string, now time.Time, reach func() error) Section {
	section := Section{Title: "Shipline CLI"}
	add := func(finding Finding) { section.Findings = append(section.Findings, finding) }
	switch {
	case cfg.Token == "":
		add(problem("Not signed in.", "shipline login"))
	case reach == nil:
		add(ok("Signed in to " + cfg.URL + " (not asked)."))
	default:
		if err := reach(); err != nil {
			add(problem(fmt.Sprintf("%s did not accept the sign-in, or could not be reached: %v", cfg.URL, err), "shipline login"))
		} else {
			add(ok("Signed in to " + cfg.URL + "."))
		}
	}
	if len(cfg.Roots) == 0 {
		add(problem("No roots: the CLI does not know where your projects are.", "shipline roots add ~/code"))
	}
	for _, root := range cfg.Roots {
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			add(problem("The root "+root+" is not a folder any more.", "shipline roots remove "+root))
		}
	}
	if len(cfg.Roots) > 0 {
		add(ok(fmt.Sprintf("%d roots.", len(cfg.Roots))))
	}
	st, err := state.Load(cacheDir)
	switch {
	case err != nil:
		add(problem("The cached state cannot be read: "+err.Error(), "shipline sync"))
	case st == nil:
		add(problem("Nothing has been synced yet, so a session gets no note.", "shipline sync"))
	default:
		synced, err := time.Parse(time.RFC3339, st.GeneratedAt)
		if err == nil && now.Sub(synced) > state.StaleAfter {
			add(problem("The last sync was on "+synced.Local().Format("2 January 2006")+": a session note may be out of date.", "shipline sync, or shipline service install to sync every half hour"))
		} else {
			add(ok(fmt.Sprintf("Synced: %d projects, %d in a slot.", len(st.Projects), len(st.Ships))))
		}
		if folder, found := state.FolderUnder(dir, cfg.Roots); !found {
			add(ok("This folder is in no project folder of the roots, so sessions here get no note."))
		} else if project := st.ProjectFor(folder); project == nil {
			add(ok("This folder (" + folder + ") is not a project in Shipline yet: shipline project adds it."))
		} else {
			add(ok(fmt.Sprintf("This folder belongs to %s (%s).", project.Title, project.Status)))
		}
	}
	return section
}

// skillLinks reports on Shipline's skills in a folder agents read: how many are there, and
// whether any link leads nowhere.
func skillLinks(dir string) Finding {
	entries, _ := os.ReadDir(dir)
	found, dangling := 0, []string{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "shipline-") {
			continue
		}
		if exists(filepath.Join(dir, entry.Name(), "SKILL.md")) {
			found++
		} else {
			dangling = append(dangling, entry.Name())
		}
	}
	if len(dangling) > 0 {
		return problem(fmt.Sprintf("%d skill links in %s lead nowhere: %s.", len(dangling), dir, strings.Join(dangling, ", ")), "run the agent's shipline setup again; it removes stale links")
	}
	if found == 0 {
		return problem("No Shipline skills in "+dir+".", "shipline setup codex (or gemini) --skills <a copy of the plugin>/skills")
	}
	return ok(fmt.Sprintf("%d skills in %s.", found, dir))
}

// Agent reports on one coding agent: whether it is on this computer at all, and whether its
// session hook, MCP server and skills are in place. home is the owner's home folder.
func Agent(name, home string) Section {
	switch name {
	case "claude":
		return claude(home)
	case "codex":
		return codex(home)
	case "agy":
		return antigravity(home)
	default:
		return gemini(home)
	}
}

func claude(home string) Section {
	section := Section{Title: "Claude Code"}
	if !exists(filepath.Join(home, ".claude")) {
		section.Findings = []Finding{ok("Not on this computer.")}
		return section
	}
	plugins, _ := filepath.Glob(filepath.Join(home, ".claude", "plugins", "cache", "shipline", "shipline", "*", "hooks", "hooks.json"))
	if len(plugins) == 0 {
		section.Findings = []Finding{problem("The Shipline plugin is not installed.", "in Claude Code: /plugin marketplace add entro314-labs/shipline-claude-plugin, then /plugin install shipline@shipline")}
		return section
	}
	section.Findings = []Finding{ok("The plugin is installed: it brings the session hook, the skills and the MCP server.")}
	return section
}

func codex(home string) Section {
	section := Section{Title: "Codex"}
	dir := os.Getenv("CODEX_HOME")
	if dir == "" {
		dir = filepath.Join(home, ".codex")
	}
	if !exists(dir) {
		section.Findings = []Finding{ok("Not on this computer.")}
		return section
	}
	add := func(finding Finding) { section.Findings = append(section.Findings, finding) }
	configText := read(filepath.Join(dir, "config.toml"))
	plugin := agentsetup.PluginEnabled(configText)
	hook := strings.Contains(read(filepath.Join(dir, "hooks.json")), hookMark)
	switch {
	case plugin && hook:
		add(problem("The session hook is there twice: from the plugin and from an earlier setup. The note is still said once.", "shipline setup codex (it takes the second one out)"))
	case plugin:
		add(ok("The Shipline plugin is installed and brings the session hook."))
	case hook:
		add(ok("The session hook is in hooks.json. Codex runs it once you trust it under /hooks."))
	default:
		add(problem("No session hook: a Codex session gets no note.", "shipline setup codex"))
	}
	if strings.Contains(configText, "[mcp_servers.shipline]") {
		add(ok("The MCP server is in config.toml."))
	} else if !plugin {
		add(problem("No MCP server: Codex cannot reach Shipline's tools.", "shipline setup codex"))
	}
	if !plugin {
		add(skillLinks(filepath.Join(home, ".agents", "skills")))
	}
	return section
}

func antigravity(home string) Section {
	section := Section{Title: "Antigravity"}
	dir := filepath.Join(home, ".gemini", "config")
	if !exists(dir) {
		section.Findings = []Finding{ok("Not on this computer.")}
		return section
	}
	plugin := filepath.Join(dir, "plugins", "shipline")
	if !exists(plugin) {
		section.Findings = []Finding{problem("The Shipline plugin is not installed.", "agy plugin install <a copy of github.com/entro314-labs/shipline-claude-plugin>")}
		return section
	}
	add := func(finding Finding) { section.Findings = append(section.Findings, finding) }
	add(ok("The plugin is installed."))
	if strings.Contains(read(filepath.Join(plugin, "hooks.json")), "--format agy") {
		add(ok("Its session hook prints what Antigravity reads."))
	} else {
		add(problem("The installed plugin has no session hook for Antigravity: it is older than 0.5.0.", "install the plugin again from a fresh copy"))
	}
	if !exists(filepath.Join(plugin, "mcp_config.json")) {
		add(problem("The installed plugin has no MCP server for Antigravity.", "install the plugin again from a fresh copy"))
	}
	return section
}

func gemini(home string) Section {
	section := Section{Title: "Gemini CLI"}
	settings := filepath.Join(home, ".gemini", "settings.json")
	if !exists(settings) {
		section.Findings = []Finding{ok("Not set up on this computer.")}
		return section
	}
	add := func(finding Finding) { section.Findings = append(section.Findings, finding) }
	text := read(settings)
	if strings.Contains(text, hookMark) {
		add(ok("The session hook is in settings.json."))
	} else {
		add(problem("No session hook: a Gemini CLI session gets no note.", "shipline setup gemini"))
	}
	var parsed struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal([]byte(text), &parsed) == nil && parsed.Servers["shipline"] != nil {
		add(ok("The MCP server is in settings.json."))
	} else {
		add(problem("No MCP server: Gemini CLI cannot reach Shipline's tools.", "shipline setup gemini"))
	}
	add(skillLinks(filepath.Join(home, ".agents", "skills")))
	return section
}
