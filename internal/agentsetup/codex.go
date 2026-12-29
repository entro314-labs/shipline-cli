// Package agentsetup connects a coding agent that has no plugin of Shipline's to Shipline the way
// the Claude Code plugin connects Claude Code: a session-start hook, the MCP server, and the
// skills where the agent looks for them. It knows Codex (this file) and Gemini CLI (gemini.go).
// Every change is a merge into a file the owner already has: what is there stays, a second run
// changes nothing, and uninstalling takes out exactly what was added. Everything is worked out
// before anything is written, and a write that fails puts back the files written before it.
package agentsetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// HookCommand is what Codex runs at the start of a session. It is silent on a machine where the
// CLI is not installed, and it never fails a session.
const HookCommand = "command -v shipline >/dev/null 2>&1 || exit 0; shipline hook session-start 2>/dev/null || true"

// hookMark is how the entry is recognised again.
const hookMark = "shipline hook session-start"

type hookEntry struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []hookCommand `json:"hooks"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// parseHooks reads a file with a "hooks" object, keeping every part it does not understand as it is.
func parseHooks(data []byte) (top map[string]json.RawMessage, events map[string][]json.RawMessage, err error) {
	top, events = map[string]json.RawMessage{}, map[string][]json.RawMessage{}
	if len(strings.TrimSpace(string(data))) == 0 {
		return top, events, nil
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, nil, fmt.Errorf("the file is not valid JSON, so it was left alone: %w", err)
	}
	if raw, has := top["hooks"]; has {
		if err := json.Unmarshal(raw, &events); err != nil {
			return nil, nil, fmt.Errorf("its hooks have a shape this program does not know, so it was left alone: %w", err)
		}
	}
	return top, events, nil
}

func writeHooks(top map[string]json.RawMessage, events map[string][]json.RawMessage) ([]byte, error) {
	raw, err := json.Marshal(events)
	if err != nil {
		return nil, err
	}
	top["hooks"] = raw
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// AddHook adds Codex's session-start hook to the contents of a hooks.json (empty for a missing
// file). changed is false when it is already there.
func AddHook(data []byte) (out []byte, changed bool, err error) {
	return addHook(data, hookEntry{
		Matcher: "startup|resume|clear|compact",
		Hooks:   []hookCommand{{Type: "command", Command: HookCommand, Timeout: 5}},
	})
}

// addHook adds a session-start entry to a file whose "hooks" object lists entries by event, which
// is how both Codex's hooks.json and Gemini CLI's settings.json hold them.
func addHook(data []byte, hook hookEntry) (out []byte, changed bool, err error) {
	top, events, err := parseHooks(data)
	if err != nil {
		return nil, false, err
	}
	for _, entry := range events["SessionStart"] {
		if strings.Contains(string(entry), hookMark) {
			return data, false, nil
		}
	}
	entry, err := json.Marshal(hook)
	if err != nil {
		return nil, false, err
	}
	events["SessionStart"] = append(events["SessionStart"], entry)
	out, err = writeHooks(top, events)
	return out, err == nil, err
}

// withoutOurs returns a SessionStart entry without Shipline's command. An entry is a matcher with
// a list of commands, and the owner may have put a command of their own beside Shipline's: that
// one stays. gone is true when Shipline's was the only command, so the entry goes too.
func withoutOurs(entry json.RawMessage) (out json.RawMessage, gone bool, err error) {
	var fields map[string]json.RawMessage
	var commands []json.RawMessage
	if err := json.Unmarshal(entry, &fields); err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(fields["hooks"], &commands); err != nil {
		return nil, false, err
	}
	kept := slices.DeleteFunc(commands, func(command json.RawMessage) bool {
		return strings.Contains(string(command), hookMark)
	})
	if len(kept) == 0 {
		return nil, true, nil
	}
	if fields["hooks"], err = json.Marshal(kept); err != nil {
		return nil, false, err
	}
	out, err = json.Marshal(fields)
	return out, false, err
}

// RemoveHook takes the session-start hook out again, and nothing else: an entry that holds
// another command as well keeps it.
func RemoveHook(data []byte) (out []byte, changed bool, err error) {
	top, events, err := parseHooks(data)
	if err != nil {
		return nil, false, err
	}
	var kept []json.RawMessage
	found := false
	for _, entry := range events["SessionStart"] {
		if !strings.Contains(string(entry), hookMark) {
			kept = append(kept, entry)
			continue
		}
		found = true
		rest, gone, err := withoutOurs(entry)
		if err != nil {
			return nil, false, fmt.Errorf("hooks.json has a shape this program does not know, so it was left alone: %w", err)
		}
		if !gone {
			kept = append(kept, rest)
		}
	}
	if !found {
		return data, false, nil
	}
	if len(kept) == 0 {
		delete(events, "SessionStart")
	} else {
		events["SessionStart"] = kept
	}
	out, err = writeHooks(top, events)
	return out, err == nil, err
}

// pluginTable is the heading Codex writes in config.toml for an installed Shipline plugin, as in
// [plugins."shipline@shipline"]: the plugin's name, then the marketplace it came from.
var pluginTable = regexp.MustCompile(`(?m)^\[plugins\."shipline@[^"\]]+"\][ \t]*$`)

// PluginEnabled says whether Codex has the Shipline plugin installed and switched on, going by
// its config.toml. The plugin brings a session hook of its own, so a second one from this
// program would say everything twice.
func PluginEnabled(config string) bool {
	for _, at := range pluginTable.FindAllStringIndex(config, -1) {
		table := config[at[1]:]
		if next := strings.Index(table, "\n["); next >= 0 {
			table = table[:next]
		}
		off := slices.ContainsFunc(strings.Split(table, "\n"), func(line string) bool {
			key, value, found := strings.Cut(line, "=")
			return found && strings.TrimSpace(key) == "enabled" && strings.TrimSpace(value) == "false"
		})
		if !off {
			return true
		}
	}
	return false
}

// Region is a marked part of a text file that this program owns.
type Region struct{ Begin, End string }

var (
	// TOML marks the part of Codex's config.toml that holds the MCP server.
	TOML = Region{"# shipline:begin", "# shipline:end"}
	// Markdown marks the part of Codex's AGENTS.md that says where the skills are.
	Markdown = Region{"<!-- shipline:begin -->", "<!-- shipline:end -->"}
)

// find returns where the region starts and ends in text; ok is false when it is not there. A
// begin without an end is an error: the file was edited by hand and is left alone.
func (r Region) find(text string) (start, end int, ok bool, err error) {
	start = strings.Index(text, r.Begin)
	if start < 0 {
		return 0, 0, false, nil
	}
	stop := strings.Index(text[start:], r.End)
	if stop < 0 {
		return 0, 0, false, fmt.Errorf("found %q without %q, so the file was left alone", r.Begin, r.End)
	}
	return start, start + stop + len(r.End), true, nil
}

// Put writes body into the region, at the end of the text when the region is new.
func (r Region) Put(text, body string) (out string, changed bool, err error) {
	block := r.Begin + "\n" + strings.TrimSpace(body) + "\n" + r.End
	start, end, ok, err := r.find(text)
	if err != nil {
		return text, false, err
	}
	if ok {
		out = text[:start] + block + text[end:]
		return out, out != text, nil
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if text != "" {
		text += "\n"
	}
	return text + block + "\n", true, nil
}

// Cut removes the region.
func (r Region) Cut(text string) (out string, changed bool, err error) {
	start, end, ok, err := r.find(text)
	if err != nil || !ok {
		return text, false, err
	}
	return strings.TrimRight(text[:start], "\n") + "\n" + strings.TrimLeft(text[end:], "\n"), true, nil
}

// MCP is the entry for Shipline's MCP server in Codex's config.toml. Codex asks the CLI for the
// sign-in header each time, so no token is written into the file.
func MCP(url string) string {
	return fmt.Sprintf("[mcp_servers.shipline]\nurl = %q\nhttp_headers_helper = \"shipline mcp-headers\"", strings.TrimRight(url, "/")+"/mcp")
}

// Note is what Codex is told in its standing instructions. Codex lists only as many skills as fit
// its budget, so the skills are named here, where it always reads.
const Note = "## Shipline\n\n" +
	"Shipline keeps track of which project is being finished. Its skills are folders in ~/.agents/skills: " +
	"shipline-today (the daily check-in), shipline-handoff (the end of a session), shipline-add (\"shipline-add <text>\" puts a task " +
	"on the backlog of the folder's project), shipline-project (adds the folder as a project), shipline-pulse, shipline-interview, " +
	"shipline-order, shipline-promote, shipline-draft, shipline-extract and shipline-fix. When the user names one, with or without a slash, read its SKILL.md and " +
	"follow it. Its operations are the tools of the MCP server \"shipline\"; the command \"shipline op\" does " +
	"the same from a shell that can reach the network."

// WriteFile replaces a file in one step, keeping its mode; a new file is private to the owner.
func WriteFile(path string, data []byte) error {
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".shipline-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	// Gone already when the rename went through.
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", path, errors.Join(err, tmp.Close()))
	}
	if err := errors.Join(tmp.Sync(), tmp.Close(), os.Chmod(tmp.Name(), mode)); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// ours says whether a link in the skills folder is one this program made: it points into the
// folder being linked from, or into a copy of the Shipline plugin's skills (an agent's plugin
// cache, a clone of the plugin). The target need not exist.
func ours(target, from string) bool {
	parent := filepath.Dir(target)
	if parent == from {
		return true
	}
	return filepath.Base(parent) == "skills" && slices.ContainsFunc(strings.Split(filepath.ToSlash(parent), "/"), func(part string) bool {
		return strings.HasPrefix(part, "shipline")
	})
}

// pruneSkills removes the links of Shipline's in to that no longer lead to a skill of from: one
// left by a renamed or removed skill, and one that points at an older copy of the plugin. A link
// that already leads to the right place stays, and so does everything that is not Shipline's.
func pruneSkills(from, to string) (pruned []string, err error) {
	entries, err := os.ReadDir(to)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", to, err)
	}
	for _, entry := range entries {
		link := filepath.Join(to, entry.Name())
		target, err := os.Readlink(link)
		if err != nil {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(to, target)
		}
		if !ours(filepath.Clean(target), from) {
			continue
		}
		// A link to a skill that is gone does not resolve, so the two are compared resolved only
		// when the wanted one exists.
		if wanted, err := filepath.EvalSymlinks(filepath.Join(from, entry.Name(), "SKILL.md")); err == nil {
			if there, err := filepath.EvalSymlinks(filepath.Join(link, "SKILL.md")); err == nil && there == wanted {
				continue
			}
		}
		if err := os.Remove(link); err != nil {
			return pruned, fmt.Errorf("remove the stale link %s: %w", link, err)
		}
		pruned = append(pruned, entry.Name())
	}
	return pruned, nil
}

// Skills lists the skill folders of from: the ones that hold a SKILL.md.
func Skills(from string) ([]string, error) {
	entries, err := os.ReadDir(from)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", from, err)
	}
	var names []string
	for _, entry := range entries {
		if _, err := os.Stat(filepath.Join(from, entry.Name(), "SKILL.md")); err == nil {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// LinkSkills links every skill folder of from into to, after removing Shipline's own links there
// that have gone stale. It returns the names it linked, the names it left alone because something
// else is already there, and the stale links it removed.
func LinkSkills(from, to string) (linked, kept, pruned []string, err error) {
	names, err := Skills(from)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return nil, nil, nil, fmt.Errorf("make %s: %w", to, err)
	}
	if pruned, err = pruneSkills(from, to); err != nil {
		return nil, nil, pruned, err
	}
	for _, name := range names {
		source, target := filepath.Join(from, name), filepath.Join(to, name)
		if _, err := os.Lstat(target); err == nil {
			there, _ := filepath.EvalSymlinks(target)
			if wanted, _ := filepath.EvalSymlinks(source); there != wanted {
				kept = append(kept, name)
			}
			continue
		}
		if err := os.Symlink(source, target); err != nil {
			return linked, kept, pruned, fmt.Errorf("link %s: %w", target, err)
		}
		linked = append(linked, name)
	}
	return linked, kept, pruned, nil
}

// file is one of Codex's files as setup found it and as it should be.
type file struct {
	path    string
	before  []byte
	existed bool
	after   []byte
	// done and same are what to say when it was changed and when it already was as wanted.
	done, same string
}

// plan reads a file of Codex's (a missing one is empty) and works out what edit makes of it.
// Nothing is written.
func plan(path, done, same string, edit func(string) (string, bool, error)) (file, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return file{}, fmt.Errorf("read %s: %w", path, err)
	}
	planned := file{path: path, before: data, existed: err == nil, after: data, done: done, same: same}
	out, changed, err := edit(string(data))
	if err != nil {
		return file{}, fmt.Errorf("%s: %w", path, err)
	}
	if changed {
		planned.after = []byte(out)
	}
	return planned, nil
}

func (f file) changed() bool { return string(f.after) != string(f.before) }

// apply writes the planned files. When one cannot be written, the ones written before it are
// put back as they were, so a failed setup leaves Codex as it found it.
func apply(files []file) (report []string, err error) {
	for at, planned := range files {
		if !planned.changed() {
			report = append(report, fmt.Sprintf("%s (%s)", planned.same, planned.path))
			continue
		}
		if err := WriteFile(planned.path, planned.after); err != nil {
			return nil, errors.Join(err, undo(files[:at]))
		}
		report = append(report, fmt.Sprintf("%s (%s)", planned.done, planned.path))
	}
	return report, nil
}

// undo puts the files back as plan read them.
func undo(files []file) error {
	var failures []error
	for _, planned := range files {
		switch {
		case !planned.changed():
		case planned.existed:
			failures = append(failures, WriteFile(planned.path, planned.before))
		default:
			failures = append(failures, os.Remove(planned.path))
		}
	}
	return errors.Join(failures...)
}

func asText(edit func([]byte) ([]byte, bool, error)) func(string) (string, bool, error) {
	return func(text string) (string, bool, error) {
		out, changed, err := edit([]byte(text))
		return string(out), changed, err
	}
}

// Install connects Codex, whose folder is codexHome, to the Shipline instance at url, and links
// the skills of the folder from into to (~/.agents/skills). An empty to links nothing: the
// skills are already where agents look.
//
// When Codex has the Shipline plugin installed, the plugin's own hook is the session hook: none
// is added, and one an earlier setup added is taken out, so the note is said once.
func Install(codexHome, url, from, to string) (report []string, err error) {
	config, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", filepath.Join(codexHome, "config.toml"), err)
	}
	hook, added, there := asText(AddHook), "Added the session hook", "The session hook is already there"
	if PluginEnabled(string(config)) {
		hook, added, there = asText(RemoveHook), "The Shipline plugin in Codex brings the session hook, so the second one was removed", "The Shipline plugin in Codex brings the session hook"
	}
	mcp := func(text string) (string, bool, error) {
		// A server the owner added by hand under the same name is theirs.
		if !strings.Contains(text, TOML.Begin) && strings.Contains(text, "[mcp_servers.shipline]") {
			return text, false, nil
		}
		return TOML.Put(text, MCP(url))
	}
	note := func(text string) (string, bool, error) { return Markdown.Put(text, Note) }
	var files []file
	for _, step := range []struct {
		name, done, same string
		edit             func(string) (string, bool, error)
	}{
		{"hooks.json", added, there, hook},
		{"config.toml", "Added the MCP server", "The MCP server is already there", mcp},
		{"AGENTS.md", "Added a note on where the skills are", "The note is already there", note},
	} {
		planned, err := plan(filepath.Join(codexHome, step.name), step.done, step.same, step.edit)
		if err != nil {
			return nil, err
		}
		files = append(files, planned)
	}
	return install(files, from, to)
}

// install checks the skills folder, writes the planned files and links the skills. Whatever
// fails, the agent's files end up as they were found.
func install(files []file, from, to string) (report []string, err error) {
	if to != "" {
		names, err := Skills(from)
		if err != nil {
			return nil, err
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("%s holds no skills: name the skills folder of a copy of the Shipline plugin", from)
		}
	}
	if report, err = apply(files); err != nil {
		return nil, err
	}
	if to == "" {
		return report, nil
	}
	linked, kept, pruned, err := LinkSkills(from, to)
	if err != nil {
		for _, name := range linked {
			err = errors.Join(err, os.Remove(filepath.Join(to, name)))
		}
		return nil, errors.Join(err, undo(files))
	}
	if len(pruned) > 0 {
		report = append(report, fmt.Sprintf("Removed %d stale links of Shipline's from %s: %s.", len(pruned), to, strings.Join(pruned, ", ")))
	}
	report = append(report, fmt.Sprintf("Linked %d skills into %s.", len(linked), to))
	if len(kept) > 0 {
		report = append(report, fmt.Sprintf("Left alone, because something else has the name: %s.", strings.Join(kept, ", ")))
	}
	return report, nil
}

// Uninstall takes out of Codex's files what Install added, and nothing beside it.
func Uninstall(codexHome string) (report []string, err error) {
	var files []file
	for _, step := range []struct {
		name, done, same string
		edit             func(string) (string, bool, error)
	}{
		{"hooks.json", "Removed the session hook", "No session hook of Shipline's", asText(RemoveHook)},
		{"config.toml", "Removed the MCP server", "No MCP server of Shipline's", TOML.Cut},
		{"AGENTS.md", "Removed the note", "No note of Shipline's", Markdown.Cut},
	} {
		planned, err := plan(filepath.Join(codexHome, step.name), step.done, step.same, step.edit)
		if err != nil {
			return nil, err
		}
		files = append(files, planned)
	}
	return apply(files)
}
