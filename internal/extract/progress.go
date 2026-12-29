package extract

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Step is one line of a running session's output, read: what to show for it now, and, when the
// line carries them, the session's last message and what the session used.
type Step struct {
	// Line is what the session just did, in a few words; empty when the line is not worth showing.
	Line string
	// Final is the session's closing message.
	Final string
	// Used is what the session cost: turns or tokens, time, money, as far as the agent says.
	Used string
	// Failed is true when the agent reports that the session ended in an error.
	Failed bool
	// Limit is true when the agent says the account's usage limit is reached: no further session
	// can run until it resets, so the run stops here.
	Limit bool
}

// short fits text on one line of a log.
func short(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > max {
		return string(runes[:max]) + "…"
	}
	return text
}

func thousands(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%.1fK", float64(n)/1000)
}

// ClaudeStep reads one line of `claude --print --output-format stream-json --verbose`: each tool
// the session asks for with what it asks it on, a note when that step was refused or failed, its
// reasoning when the line carries any, and the closing result with turns, time, tokens and cost.
func ClaudeStep(line []byte) Step {
	var event struct {
		Type    string `json:"type"`
		Message struct {
			Content []struct {
				Type     string                     `json:"type"`
				Name     string                     `json:"name"`
				Thinking string                     `json:"thinking"`
				Input    map[string]json.RawMessage `json:"input"`
				IsError  bool                       `json:"is_error"`
				Content  json.RawMessage            `json:"content"`
			} `json:"content"`
		} `json:"message"`
		RateLimit struct {
			Status string `json:"status"`
			Type   string `json:"rateLimitType"`
		} `json:"rate_limit_info"`
		Result   string  `json:"result"`
		IsError  bool    `json:"is_error"`
		Turns    int     `json:"num_turns"`
		Duration int     `json:"duration_ms"`
		Cost     float64 `json:"total_cost_usd"`
		Usage    struct {
			Input      int `json:"input_tokens"`
			CacheWrite int `json:"cache_creation_input_tokens"`
			CacheRead  int `json:"cache_read_input_tokens"`
			Output     int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(line, &event) != nil {
		return Step{}
	}
	switch event.Type {
	case "assistant":
		var lines []string
		for _, block := range event.Message.Content {
			switch block.Type {
			case "thinking":
				if text := short(block.Thinking, 200); text != "" {
					lines = append(lines, "Thinking: "+text)
				}
			case "tool_use":
				on := ""
				for _, key := range []string{"file_path", "pattern", "command", "path"} {
					var value string
					if json.Unmarshal(block.Input[key], &value) == nil && value != "" {
						on = " " + short(value, 140)
						break
					}
				}
				lines = append(lines, block.Name+on)
			}
		}
		return Step{Line: strings.Join(lines, "\n")}
	case "user":
		// A step printed above was only asked for. One that was refused (a command outside the
		// few the session may run) or that failed is said so here.
		var lines []string
		for _, block := range event.Message.Content {
			if block.Type != "tool_result" || !block.IsError {
				continue
			}
			var why string
			if json.Unmarshal(block.Content, &why) != nil {
				var parts []struct {
					Text string `json:"text"`
				}
				if json.Unmarshal(block.Content, &parts) == nil && len(parts) > 0 {
					why = parts[0].Text
				}
			}
			lines = append(lines, "  refused or failed: "+short(why, 140))
		}
		return Step{Line: strings.Join(lines, "\n")}
	case "rate_limit_event":
		// Claude Code reports where the account stands against its limits with every call. Any
		// status but "allowed" means the next call is refused.
		if status := event.RateLimit.Status; status != "" && !strings.HasPrefix(status, "allowed") {
			return Step{Limit: true, Line: "Claude's usage limit is reached (" + strings.ReplaceAll(event.RateLimit.Type, "_", " ") + ")."}
		}
		return Step{}
	case "result":
		input := event.Usage.Input + event.Usage.CacheWrite + event.Usage.CacheRead
		return Step{
			Final:  event.Result,
			Failed: event.IsError,
			Used: fmt.Sprintf("%d turns in %d s, %s input tokens (%s read from cache) and %s output, $%.2f",
				event.Turns, event.Duration/1000, thousands(input), thousands(event.Usage.CacheRead), thousands(event.Usage.Output), event.Cost),
		}
	}
	return Step{}
}

// CodexStep reads one line of `codex exec --json`: each command the session ran, its reasoning
// and what it says along the way, the tokens the turn used, and a turn that failed with what
// Codex said about it. A failure that names the usage limit ends the run (see Step.Limit). Its
// closing message is the findings, which are read from the file Codex writes them to, so it is
// not shown.
func CodexStep(line []byte) Step {
	var event struct {
		Type string `json:"type"`
		Item struct {
			Type     string `json:"type"`
			Command  string `json:"command"`
			ExitCode *int   `json:"exit_code"`
			Text     string `json:"text"`
		} `json:"item"`
		Usage struct {
			Input     int `json:"input_tokens"`
			Cached    int `json:"cached_input_tokens"`
			Output    int `json:"output_tokens"`
			Reasoning int `json:"reasoning_output_tokens"`
		} `json:"usage"`
		// An "error" event carries its message at the top, a "turn.failed" one under error.
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &event) != nil {
		return Step{}
	}
	switch event.Type {
	case "item.completed":
		switch event.Item.Type {
		case "command_execution":
			// Codex runs a command through a login shell; the command itself is what matters.
			command := event.Item.Command
			if _, inner, wrapped := strings.Cut(command, " -lc "); wrapped {
				command = strings.Trim(inner, "'\"")
			}
			failed := ""
			if event.Item.ExitCode != nil && *event.Item.ExitCode != 0 {
				failed = fmt.Sprintf(" (exit %d)", *event.Item.ExitCode)
			}
			return Step{Line: "Ran " + short(command, 140) + failed}
		case "reasoning":
			if text := short(event.Item.Text, 200); text != "" {
				return Step{Line: "Thinking: " + text}
			}
		case "agent_message":
			if text := strings.TrimSpace(event.Item.Text); text != "" && !strings.HasPrefix(text, "{") {
				return Step{Line: "Codex: " + short(text, 200)}
			}
		}
	case "turn.failed", "error":
		why := event.Error.Message
		if why == "" {
			why = event.Message
		}
		// Codex words it "You've hit your usage limit", with what to do about it after.
		limit := strings.Contains(strings.ToLower(why), "usage limit")
		return Step{Failed: true, Limit: limit, Final: short(why, 300)}
	case "turn.completed":
		return Step{Used: fmt.Sprintf("%s input tokens (%s read from cache) and %s output, %s of it reasoning",
			thousands(event.Usage.Input), thousands(event.Usage.Cached), thousands(event.Usage.Output), thousands(event.Usage.Reasoning))}
	}
	return Step{}
}
