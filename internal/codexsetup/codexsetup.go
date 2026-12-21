// Package codexsetup connects Codex to Shipline the way the Claude Code plugin connects Claude
// Code: a session-start hook, the MCP server, and a note in Codex's standing instructions that
// says where the skills are. Every change is a merge into a file the owner already has: what is
// there stays, a second run changes nothing, and Remove takes out exactly what was added.
package codexsetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// HookCommand is what Codex runs at the start of a session. It is silent on a machine where the
// CLI is not installed, and it never fails a session.
const HookCommand = "command -v shipline >/dev/null 2>&1 || exit 0; shipline hook session-start 2>/dev/null || true"

// hookMark is how the entry is recognised again.
const hookMark = "shipline hook session-start"

type hookEntry struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// parseHooks reads a hooks.json, keeping every part it does not understand as it is.
func parseHooks(data []byte) (top map[string]json.RawMessage, events map[string][]json.RawMessage, err error) {
	top, events = map[string]json.RawMessage{}, map[string][]json.RawMessage{}
	if len(strings.TrimSpace(string(data))) == 0 {
		return top, events, nil
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, nil, fmt.Errorf("hooks.json is not valid JSON, so it was left alone: %w", err)
	}
	if raw, has := top["hooks"]; has {
		if err := json.Unmarshal(raw, &events); err != nil {
			return nil, nil, fmt.Errorf("hooks.json has a shape this program does not know, so it was left alone: %w", err)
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

// AddHook adds the session-start hook to the contents of a hooks.json (empty for a missing
// file). changed is false when it is already there.
func AddHook(data []byte) (out []byte, changed bool, err error) {
	top, events, err := parseHooks(data)
	if err != nil {
		return nil, false, err
	}
	for _, entry := range events["SessionStart"] {
		if strings.Contains(string(entry), hookMark) {
			return data, false, nil
		}
	}
	entry, err := json.Marshal(hookEntry{
		Matcher: "startup|resume|clear|compact",
		Hooks:   []hookCommand{{Type: "command", Command: HookCommand, Timeout: 5}},
	})
	if err != nil {
		return nil, false, err
	}
	events["SessionStart"] = append(events["SessionStart"], entry)
	out, err = writeHooks(top, events)
	return out, err == nil, err
}

// RemoveHook takes the session-start hook out again.
func RemoveHook(data []byte) (out []byte, changed bool, err error) {
	top, events, err := parseHooks(data)
	if err != nil {
		return nil, false, err
	}
	var kept []json.RawMessage
	for _, entry := range events["SessionStart"] {
		if !strings.Contains(string(entry), hookMark) {
			kept = append(kept, entry)
		}
	}
	if len(kept) == len(events["SessionStart"]) {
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

// LinkSkills links every skill folder of from into to, and returns the names it linked and the
// names it left alone because something else is already there.
func LinkSkills(from, to string) (linked, kept []string, err error) {
	entries, err := os.ReadDir(from)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", from, err)
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return nil, nil, fmt.Errorf("make %s: %w", to, err)
	}
	for _, entry := range entries {
		source := filepath.Join(from, entry.Name())
		if _, err := os.Stat(filepath.Join(source, "SKILL.md")); err != nil {
			continue
		}
		target := filepath.Join(to, entry.Name())
		if _, err := os.Lstat(target); err == nil {
			there, _ := filepath.EvalSymlinks(target)
			if wanted, _ := filepath.EvalSymlinks(source); there != wanted {
				kept = append(kept, entry.Name())
			}
			continue
		}
		if err := os.Symlink(source, target); err != nil {
			return linked, kept, fmt.Errorf("link %s: %w", target, err)
		}
		linked = append(linked, entry.Name())
	}
	return linked, kept, nil
}
