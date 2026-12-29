package agentsetup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// GeminiHookCommand is what Gemini CLI runs at the start of a session. Gemini CLI reads a hook's
// output as JSON and nothing else, so the command prints an empty object where the CLI is not
// installed or has nothing to say, and it never fails a session.
const GeminiHookCommand = "command -v shipline >/dev/null 2>&1 || { printf '{}'; exit 0; }; shipline hook session-start --format gemini 2>/dev/null || printf '{}'"

// geminiServer is Shipline's MCP server as Gemini CLI starts it: the CLI itself, which passes
// the requests on with the saved sign-in, so no token is written into the settings.
var geminiServer = map[string]any{"command": "shipline", "args": []string{"mcp"}}

func geminiServerJSON() []byte {
	// A map of strings and a list of strings always encodes.
	data, _ := json.Marshal(geminiServer)
	return data
}

// same says whether two JSON values hold the same thing, whatever their spacing and key order.
func same(a, b []byte) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	x, _ := json.Marshal(left)
	y, _ := json.Marshal(right)
	return bytes.Equal(x, y)
}

// servers reads the mcpServers object of a settings.json, keeping what it does not understand.
func servers(data []byte) (top, list map[string]json.RawMessage, err error) {
	top, list = map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(data))) == 0 {
		return top, list, nil
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, nil, fmt.Errorf("the file is not valid JSON, so it was left alone: %w", err)
	}
	if raw, has := top["mcpServers"]; has {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, nil, fmt.Errorf("its mcpServers have a shape this program does not know, so it was left alone: %w", err)
		}
	}
	return top, list, nil
}

func writeServers(top, list map[string]json.RawMessage) (string, error) {
	if len(list) == 0 {
		delete(top, "mcpServers")
	} else {
		raw, err := json.Marshal(list)
		if err != nil {
			return "", err
		}
		top["mcpServers"] = raw
	}
	out, err := json.MarshalIndent(top, "", "  ")
	return string(out) + "\n", err
}

// addGemini merges the session hook and the MCP server into the text of a settings.json. A
// server the owner added under the same name is theirs and stays.
func addGemini(text string) (string, bool, error) {
	hooked, hookAdded, err := addHook([]byte(text), hookEntry{
		// Milliseconds here, where Codex and Claude Code count seconds.
		Hooks: []hookCommand{{Type: "command", Command: GeminiHookCommand, Timeout: 5000}},
	})
	if err != nil {
		return text, false, err
	}
	top, list, err := servers(hooked)
	if err != nil {
		return text, false, err
	}
	if _, has := list["shipline"]; has {
		return string(hooked), hookAdded, nil
	}
	list["shipline"] = geminiServerJSON()
	out, err := writeServers(top, list)
	return out, err == nil, err
}

// removeGemini takes the session hook and the MCP server out again. A server under Shipline's
// name that is not the one this program writes is the owner's and stays.
func removeGemini(text string) (string, bool, error) {
	unhooked, hookRemoved, err := RemoveHook([]byte(text))
	if err != nil {
		return text, false, err
	}
	top, list, err := servers(unhooked)
	if err != nil {
		return text, false, err
	}
	if !same(list["shipline"], geminiServerJSON()) {
		return string(unhooked), hookRemoved, nil
	}
	delete(list, "shipline")
	out, err := writeServers(top, list)
	return out, err == nil, err
}

// InstallGemini connects Gemini CLI, whose folder is geminiHome (~/.gemini): the session hook and
// Shipline's MCP server in its settings.json, and the skills of the folder from linked into to
// (~/.agents/skills, which Gemini CLI reads beside its own). An empty to links nothing.
func InstallGemini(geminiHome, from, to string) (report []string, err error) {
	settings, err := plan(filepath.Join(geminiHome, "settings.json"),
		"Added the session hook and the MCP server", "The session hook and the MCP server are already there", addGemini)
	if err != nil {
		return nil, err
	}
	return install([]file{settings}, from, to)
}

// UninstallGemini takes out of Gemini CLI's settings what InstallGemini added, and nothing beside it.
func UninstallGemini(geminiHome string) (report []string, err error) {
	settings, err := plan(filepath.Join(geminiHome, "settings.json"),
		"Removed the session hook and the MCP server", "Nothing of Shipline's", removeGemini)
	if err != nil {
		return nil, err
	}
	return apply([]file{settings})
}
