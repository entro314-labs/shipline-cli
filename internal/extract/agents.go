package extract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// owner is the project folder a working directory belongs to: the one with the longest matching
// path, so "kite-docs" is not taken for a subfolder of "kite". "" when it is in none.
func owner(dir string, folders []string) string {
	best := ""
	for _, folder := range folders {
		if (dir == folder || strings.HasPrefix(dir, folder+string(filepath.Separator))) && len(folder) > len(best) {
			best = folder
		}
	}
	return best
}

// newestFirst sorts files by when they were last written, newest first, and keeps MaxSessions.
func newestFirst(files []string) []string {
	when := map[string]int64{}
	for _, file := range files {
		if info, err := os.Stat(file); err == nil {
			when[file] = info.ModTime().UnixNano()
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return when[files[i]] > when[files[j]] })
	if len(files) > MaxSessions {
		files = files[:MaxSessions]
	}
	return files
}

// antigravitySurfaces are the folders under ~/.gemini where Antigravity keeps conversations: its
// CLI, its app and its IDE.
var antigravitySurfaces = []string{"antigravity-cli", "antigravity", "antigravity-ide"}

// AntigravityTranscripts finds the transcripts of Antigravity conversations held in the given
// project folders or below them, by folder, newest first.
//
// Antigravity keeps each conversation's transcript under brain/<id>/ and says which folders a
// conversation worked in only in a SQLite file (conversation_summaries.db). This program has no
// SQLite of its own, so it asks the sqlite3 command, which macOS ships and most Linux systems
// have. Without it the transcripts are not looked at, and skipped says so. A conversation
// started by another (a subagent) is left out: its work is in its parent's transcript.
func AntigravityTranscripts(ctx context.Context, geminiHome string, folders []string) (found map[string][]string, skipped string, err error) {
	found = map[string][]string{}
	for _, surface := range antigravitySurfaces {
		dir := filepath.Join(geminiHome, surface)
		db := filepath.Join(dir, "conversation_summaries.db")
		if _, err := os.Stat(db); errors.Is(err, os.ErrNotExist) {
			continue
		}
		sqlite, err := exec.LookPath("sqlite3")
		if err != nil {
			return found, "Antigravity's conversations were not looked at: the sqlite3 command, which reads its list of them, is not installed.", nil
		}
		// Read-only and without locking: Antigravity may have the file open.
		source := (&url.URL{Scheme: "file", Path: db, RawQuery: "mode=ro&immutable=1"}).String()
		out, err := exec.CommandContext(ctx, sqlite, "-json", source,
			"select conversation_id, workspace_uris from conversation_summaries where parent_conversation_id = ''").Output()
		if err != nil {
			return found, fmt.Sprintf("Antigravity's conversations under %s were not looked at: its list of them could not be read.", dir), nil
		}
		var rows []struct {
			ID         string `json:"conversation_id"`
			Workspaces string `json:"workspace_uris"`
		}
		// No rows is no output at all.
		if len(strings.TrimSpace(string(out))) > 0 {
			if err := json.Unmarshal(out, &rows); err != nil {
				return found, "", fmt.Errorf("read Antigravity's list of conversations: %w", err)
			}
		}
		for _, row := range rows {
			transcript := filepath.Join(dir, "brain", row.ID, ".system_generated", "logs", "transcript.jsonl")
			if _, err := os.Stat(transcript); err != nil {
				continue
			}
			// The folders a conversation worked in, as file:// addresses.
			var workspaces []string
			if json.Unmarshal([]byte(row.Workspaces), &workspaces) != nil {
				continue
			}
			for _, workspace := range workspaces {
				address, err := url.Parse(workspace)
				if err != nil || address.Scheme != "file" {
					continue
				}
				if folder := owner(address.Path, folders); folder != "" {
					found[folder] = append(found[folder], transcript)
					break
				}
			}
		}
	}
	for folder, files := range found {
		found[folder] = newestFirst(files)
	}
	return found, skipped, nil
}

// GeminiSessions finds the Gemini CLI session files of work done in the given project folders or
// below them, by folder, newest first. Gemini CLI keeps a project's sessions under
// ~/.gemini/tmp/<name>/chats, and writes the folder the name stands for into .project_root
// beside them.
func GeminiSessions(geminiHome string, folders []string) (map[string][]string, error) {
	found := map[string][]string{}
	roots, err := filepath.Glob(filepath.Join(geminiHome, "tmp", "*", ".project_root"))
	if err != nil {
		return nil, fmt.Errorf("look for Gemini CLI sessions: %w", err)
	}
	for _, marker := range roots {
		data, err := os.ReadFile(marker)
		if err != nil {
			continue
		}
		folder := owner(strings.TrimSpace(string(data)), folders)
		if folder == "" {
			continue
		}
		sessions, _ := filepath.Glob(filepath.Join(filepath.Dir(marker), "chats", "session-*.jsonl"))
		found[folder] = append(found[folder], sessions...)
	}
	for folder, files := range found {
		found[folder] = newestFirst(files)
	}
	return found, nil
}

// Of gathers the files found for a job's folders, newest first, and keeps MaxSessions.
func Of(found map[string][]string, folders []string) []string {
	var files []string
	for _, folder := range folders {
		files = append(files, found[folder]...)
	}
	return newestFirst(files)
}
