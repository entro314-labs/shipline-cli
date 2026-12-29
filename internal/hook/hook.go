// Package hook is the session-start hook as each agent speaks it: what an agent hands the hook
// on stdin, and the form it wants the note back in. Claude Code and Codex take plain text;
// Antigravity and Gemini CLI read the output as JSON and drop anything else.
package hook

import (
	"encoding/json"
	"fmt"
	"io"
)

// Payload is what an agent hands a session-start hook, as far as the note needs it. Each agent
// fills the fields it has.
type Payload struct {
	// Cwd is the folder the session works in (Claude Code, Codex, Gemini CLI). Antigravity runs
	// a plugin's hook from the plugin's own folder, and names the session's folders separately.
	Cwd            string   `json:"cwd"`
	WorkspacePaths []string `json:"workspacePaths"`
	// The session by its id: session_id in Claude Code, Codex and Gemini CLI, conversationId in
	// Antigravity.
	SessionID      string `json:"session_id"`
	ConversationID string `json:"conversationId"`
}

// Read decodes the hook's input. No input at all is an empty payload.
func Read(stdin io.Reader) (Payload, error) {
	var payload Payload
	data, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		return payload, fmt.Errorf("read the hook input: %w", err)
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &payload); err != nil {
			return payload, fmt.Errorf("the hook input is not JSON: %w", err)
		}
	}
	return payload, nil
}

// Dir is the folder the session works in, or "" when the agent did not say: the first workspace
// folder where the agent names them, else the working directory it reports.
func (p Payload) Dir() string {
	if len(p.WorkspacePaths) > 0 && p.WorkspacePaths[0] != "" {
		return p.WorkspacePaths[0]
	}
	return p.Cwd
}

// Session is the id the agent gave the session, or "".
func (p Payload) Session() string {
	if p.SessionID != "" {
		return p.SessionID
	}
	return p.ConversationID
}

// The formats a note can be printed in, by the agent that reads it.
const (
	Claude = "claude" // Claude Code and Codex: the note as plain text.
	Agy    = "agy"    // Antigravity: a system message to add to the conversation.
	Gemini = "gemini" // Gemini CLI: additional context for the session.
)

// Output is what the hook prints for a note in the form an agent reads. With nothing to say it is
// nothing for an agent that takes text, and an empty JSON object for one that parses the output.
func Output(format, note string) (string, error) {
	var value any
	switch format {
	case Claude:
		if note == "" {
			return "", nil
		}
		return note + "\n", nil
	case Agy:
		value = map[string]any{}
		if note != "" {
			value = map[string]any{"injectSteps": []any{
				map[string]any{"systemMessage": map[string]string{"systemMessage": note}},
			}}
		}
	case Gemini:
		value = map[string]any{}
		if note != "" {
			value = map[string]any{"hookSpecificOutput": map[string]string{
				"hookEventName":     "SessionStart",
				"additionalContext": note,
			}}
		}
	default:
		return "", fmt.Errorf("unknown format %q: use claude, agy or gemini", format)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}
