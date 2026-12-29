package hook

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPayloadNamesTheFolderAndTheSessionOfEachAgent(t *testing.T) {
	for input, want := range map[string][2]string{
		`{"cwd":"/code/boats","session_id":"s1"}`:                                                          {"/code/boats", "s1"},
		`{"cwd":"/plugins/shipline","workspacePaths":["/code/boats","/code/kites"],"conversationId":"c1"}`: {"/code/boats", "c1"},
		``: {"", ""},
	} {
		payload, err := Read(strings.NewReader(input))
		if err != nil || payload.Dir() != want[0] || payload.Session() != want[1] {
			t.Errorf("%s: got %q, %q (err %v)", input, payload.Dir(), payload.Session(), err)
		}
	}
	if _, err := Read(strings.NewReader("not json")); err == nil {
		t.Error("input that is not JSON was accepted")
	}
}

func TestOutputSpeaksEachAgentsForm(t *testing.T) {
	note := "Shipping: \"Boats\" holds the product slot.\nNext: fix payments."
	if out, _ := Output(Claude, note); out != note+"\n" {
		t.Errorf("claude: got %q", out)
	}
	if out, _ := Output(Claude, ""); out != "" {
		t.Errorf("claude with nothing to say: got %q", out)
	}
	var agy struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	out, _ := Output(Agy, note)
	if err := json.Unmarshal([]byte(out), &agy); err != nil || len(agy.InjectSteps) != 1 || agy.InjectSteps[0].SystemMessage.SystemMessage != note {
		t.Errorf("agy: got %s (err %v)", out, err)
	}
	var gemini struct {
		Specific struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	out, _ = Output(Gemini, note)
	if err := json.Unmarshal([]byte(out), &gemini); err != nil || gemini.Specific.Context != note || gemini.Specific.Event != "SessionStart" {
		t.Errorf("gemini: got %s (err %v)", out, err)
	}
	// An agent that parses the output gets an object even when there is nothing to say.
	for _, format := range []string{Agy, Gemini} {
		if out, _ := Output(format, ""); strings.TrimSpace(out) != "{}" {
			t.Errorf("%s with nothing to say: got %q", format, out)
		}
	}
	if _, err := Output("cursor", note); err == nil {
		t.Error("an unknown format was accepted")
	}
}
