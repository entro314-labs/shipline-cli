package extract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// plainValue reports whether a front matter value written on its key's line is one a strict YAML
// reader takes as plain text. ": " inside it starts a mapping and " #" a comment, and a few first
// characters are syntax; a description with a colon in it has to be folded (">-") instead.
func plainValue(value string) bool {
	if value == "" || strings.Contains(value, ": ") || strings.HasSuffix(value, ":") || strings.Contains(value, " #") {
		return false
	}
	return !strings.ContainsRune("!&*[]{}|>@`\"'%#,?-", rune(value[0]))
}

// Agents read a skill's name and description from its front matter, and some read it with a
// strict YAML parser: one line it rejects and the skill is listed without a description, or not
// at all. Four skills shipped that way, with ": " in a plain description.
func TestSkillFrontMatterIsStrictYAML(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "claude-plugin", "skills", "*", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		// The CLI's own repository carries no plugin; the check runs where both sit side by side.
		t.Skip("the plugin's skills are not beside this folder")
	}
	for _, file := range files {
		folder := filepath.Base(filepath.Dir(file))
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		rest, opened := strings.CutPrefix(string(data), "---\n")
		front, _, closed := strings.Cut(rest, "\n---\n")
		if !opened || !closed {
			t.Errorf("%s: no front matter between two --- lines", folder)
			continue
		}
		keys := map[string]string{}
		folded := ""
		for line := range strings.SplitSeq(front, "\n") {
			if text, indented := strings.CutPrefix(line, "  "); indented && folded != "" {
				keys[folded] += text
				continue
			}
			key, value, found := strings.Cut(line, ": ")
			switch {
			case !found:
				t.Errorf("%s: front matter line is not \"key: value\": %q", folder, line)
			case value == ">-":
				folded = key
			case !plainValue(value):
				t.Errorf("%s: %s is not plain YAML (a \": \" or \" #\" inside it, or a first character YAML reads as syntax); fold it with \">-\"", folder, key)
			default:
				folded = ""
				keys[key] = value
			}
		}
		if keys["name"] != folder {
			t.Errorf("%s: name is %q, want the folder's name", folder, keys["name"])
		}
		if keys["description"] == "" {
			t.Errorf("%s: no description", folder)
		}
	}
}
