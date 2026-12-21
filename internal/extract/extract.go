// Package extract prepares the search for open work in a project: which Claude Code transcript
// folders and Codex session files belong to it, what the headless session is asked, and what it
// may do. The reading itself is done by an agent on this machine, Claude Code or Codex,
// following the shipline-extract skill; only the items it finds are sent to Shipline.
//
// The session reads text nobody vetted (docs, transcripts) with nobody watching, so it is shut
// in. Claude Code gets the read and search tools and a short list of commands, none of the
// owner's own permission rules, no MCP servers, no network tool and nothing that writes a file.
// Codex runs in its read-only sandbox: it can read files and run commands, and can neither
// write nor reach the network, so this program does the sending for it (see codex.go).
package extract

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// Job is one project to look through.
type Job struct {
	Slug  string
	Title string
	// Folders are the project's folders on this machine, absolute.
	Folders []string
	// Transcripts are the folders holding Claude Code transcripts of work in them, absolute.
	Transcripts []string
	// Sessions are the Codex session files of work in them, absolute, newest first.
	Sessions []string
	// Cutoff is when this project was last looked through; zero means a full pass.
	Cutoff time.Time
	// ChangedFiles lists repository-relative files changed since the last scan, keyed by folder.
	ChangedFiles map[string][]string
}

// Encode is the name Claude Code gives the transcript folder of a working directory: the path
// with every character that is not a letter or a digit turned into a dash.
func Encode(path string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, path)
}

// TranscriptDirs picks, from the entries of Claude Code's projects folder, the ones that hold
// work done in the given folders or below them. An entry belongs to the folder with the longest
// matching path, so "kite-docs" is not taken for a subfolder of "kite" when it is a
// folder of its own. all holds every project folder of the configured roots, mine those of
// this project; both are absolute paths.
func TranscriptDirs(entries, all, mine []string) []string {
	owner := func(entry string) string {
		best := ""
		for _, folder := range all {
			encoded := Encode(folder)
			if (entry == encoded || strings.HasPrefix(entry, encoded+"-")) && len(folder) > len(best) {
				best = folder
			}
		}
		return best
	}
	wanted := map[string]bool{}
	for _, folder := range mine {
		wanted[folder] = true
	}
	var found []string
	for _, entry := range entries {
		if folder := owner(entry); folder != "" && wanted[folder] {
			found = append(found, entry)
		}
	}
	sort.Strings(found)
	return found
}

// Newest is the latest change time of any file directly inside the folders and of the files
// named; the zero time when there is none.
func Newest(dirs, files []string) time.Time {
	var newest time.Time
	for _, file := range files {
		if info, err := os.Stat(file); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if info, err := entry.Info(); err == nil && info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
	}
	return newest
}

// SkillPath is where the shipline-extract skill file is on this machine: linked for any agent, or
// inside the Claude Code plugin.
func SkillPath(home string) (string, error) {
	candidates := []string{
		filepath.Join(home, ".claude", "skills", "shipline-extract", "SKILL.md"),
		filepath.Join(home, ".agents", "skills", "shipline-extract", "SKILL.md"),
	}
	plugins, _ := filepath.Glob(filepath.Join(home, ".claude", "plugins", "*", "*", "*", "*", "skills", "shipline-extract", "SKILL.md"))
	for _, path := range append(candidates, plugins...) {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", errors.New("the shipline-extract skill was not found: install the Shipline plugin for Claude Code, or run `shipline setup codex --skills PATH` with the path of the skills folder in a copy of the plugin (github.com/entro314-labs/shipline-claude-plugin)")
}

// FindSkill returns the instructions of the shipline-extract skill, without its front matter. The
// skill file is the one place they are written; the session is handed its text, because a
// session that loads none of the owner's settings does not see the owner's skills either.
func FindSkill(home string) (string, error) {
	path, err := SkillPath(home)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read the shipline-extract skill: %w", err)
	}
	text := string(data)
	if rest, found := strings.CutPrefix(text, "---\n"); found {
		if _, body, closed := strings.Cut(rest, "\n---\n"); closed {
			text = body
		}
	}
	return strings.TrimSpace(text), nil
}

// SessionsSince returns the session files modified after cutoff, or all files when cutoff is zero.
func SessionsSince(files []string, cutoff time.Time) []string {
	if cutoff.IsZero() {
		return files
	}
	var kept []string
	for _, file := range files {
		if info, err := os.Stat(file); err == nil && info.ModTime().After(cutoff) {
			kept = append(kept, file)
		}
	}
	return kept
}

// places says where the job's reading is: the project's folders, and the transcripts and
// session files of work in them.
func places(b *strings.Builder, job Job) {
	b.WriteString("Its folders on this machine:\n")
	for _, folder := range job.Folders {
		fmt.Fprintf(b, "- %s\n", folder)
	}
	if !job.Cutoff.IsZero() {
		fmt.Fprintf(b, "Incremental pass: this project was last scanned on %s. Focus on changes, commits, and transcripts after that date rather than re-reading unchanged files.\n", job.Cutoff.UTC().Format("2006-01-02"))
		for _, folder := range job.Folders {
			if changed := job.ChangedFiles[folder]; len(changed) > 0 {
				fmt.Fprintf(b, "Files changed in %s since the last scan:\n", folder)
				for _, file := range changed {
					fmt.Fprintf(b, "- %s\n", file)
				}
			}
		}
	}
	if len(job.Transcripts) == 0 {
		b.WriteString("There are no Claude Code transcripts of work in them.\n")
	} else {
		b.WriteString("Folders with Claude Code transcripts of work in them:\n")
		for _, dir := range job.Transcripts {
			fmt.Fprintf(b, "- %s\n", dir)
		}
	}
	if len(job.Sessions) > 0 {
		b.WriteString("Codex session files of work in them, newest first:\n")
		for _, file := range job.Sessions {
			fmt.Fprintf(b, "- %s\n", file)
		}
	}
}

// Prompt is what the headless session is asked to do: the skill's instructions, then the job.
func Prompt(job Job, skill string, dryRun bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Follow the instructions between the markers for the Shipline project %q (slug %s).\n", job.Title, job.Slug)
	fmt.Fprintf(&b, "\n<instructions>\n%s\n</instructions>\n\n", skill)
	places(&b, job)
	if dryRun {
		b.WriteString("This is a dry run: propose nothing, and print what you would have proposed.\n")
	}
	b.WriteString("Nobody is watching this session, so do not ask questions: finish, and report.\n")
	return b.String()
}

// Args are the arguments of the claude command for a job. The session has the read and search
// tools and a shell that runs only what is listed: git's read-only commands and the Shipline
// operations it needs. A dry run is not given the one that proposes. No settings file is loaded,
// so no rule of the owner's widens this, anything else is refused without asking, and no MCP
// server is started.
func Args(job Job, skill string, dryRun bool) []string {
	allowed := []string{
		"Read", "Glob", "Grep",
		"Bash(git log:*)", "Bash(git show:*)", "Bash(git status:*)", "Bash(git diff:*)",
		"Bash(shipline op items.known:*)", "Bash(shipline where:*)",
	}
	if !dryRun {
		allowed = append(allowed, "Bash(shipline op inbox.propose:*)")
	}
	args := []string{
		"--print", Prompt(job, skill, dryRun),
		// One JSON object per line as the session works, so each step can be shown; see ClaudeStep.
		"--output-format", "stream-json", "--verbose",
		"--tools", "Read,Glob,Grep,Bash",
		"--allowedTools", strings.Join(allowed, ","),
		"--setting-sources", "",
		"--permission-mode", "dontAsk",
		"--strict-mcp-config",
	}
	extra := append(append([]string{}, job.Folders[1:]...), job.Transcripts...)
	// Codex keeps the sessions of every project of a day in one folder; the session may read
	// only the days that hold a file of this project.
	for _, file := range job.Sessions {
		if day := filepath.Dir(file); !slices.Contains(extra, day) {
			extra = append(extra, day)
		}
	}
	if len(extra) > 0 {
		args = append(args, "--add-dir")
		args = append(args, extra...)
	}
	return args
}

// Runner is the agent that does the reading.
type Runner string

const (
	Claude Runner = "claude"
	Codex  Runner = "codex"
)

// systemDirs are the usual install places outside the home folder.
var systemDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

// Find locates the command of a runner. A service started by launchd or systemd has a short
// PATH, so the usual install places are tried as well.
func Find(runner Runner, home string, lookPath func(string) (string, error)) (string, error) {
	name := string(runner)
	if path, err := lookPath(name); err == nil {
		return path, nil
	}
	candidates := []string{filepath.Join(home, ".local", "bin", name)}
	for _, dir := range systemDirs {
		candidates = append(candidates, filepath.Join(dir, name))
	}
	if runner == Claude {
		candidates = append(candidates, filepath.Join(home, ".claude", "local", "claude"))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("the %s command was not found: install it, or put %s on the PATH", name, name)
}

// Choose picks the agent that reads, and finds its command. wanted is the owner's choice, or ""
// when they made none: then Claude Code when it is installed, and Codex only when Claude Code
// is not. With both installed it never moves from one to the other by itself, because the
// choice decides whose model reads the transcripts.
func Choose(wanted, home string, lookPath func(string) (string, error)) (Runner, string, error) {
	switch wanted {
	case string(Claude), string(Codex):
		path, err := Find(Runner(wanted), home, lookPath)
		return Runner(wanted), path, err
	case "":
		if path, err := Find(Claude, home, lookPath); err == nil {
			return Claude, path, nil
		}
		if path, err := Find(Codex, home, lookPath); err == nil {
			return Codex, path, nil
		}
		return "", "", errors.New("neither the claude nor the codex command was found: install Claude Code or Codex, or put one on the PATH")
	}
	return "", "", fmt.Errorf("unknown agent %q: use claude or codex", wanted)
}

// LogEntry records when a project was last looked through and each folder's HEAD at that time.
type LogEntry struct {
	At       time.Time         `json:"at"`
	HeadSHAs map[string]string `json:"headShas,omitempty"`
}

// UnmarshalJSON accepts either the current object format or a legacy bare RFC3339 timestamp string.
func (e *LogEntry) UnmarshalJSON(data []byte) error {
	var ts time.Time
	if err := json.Unmarshal(data, &ts); err == nil {
		e.At = ts
		e.HeadSHAs = nil
		return nil
	}
	type alias LogEntry
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = LogEntry(raw)
	return nil
}

// Log remembers when each project was last looked through, so a project nothing happened in is
// not read again and subsequent passes can focus on what changed since the cutoff.
type Log map[string]LogEntry

func logPath(cacheDir string) string { return filepath.Join(cacheDir, "shipline", "extract.json") }

// LoadLog reads the log. A missing file is an empty log.
func LoadLog(cacheDir string) (Log, error) {
	data, err := os.ReadFile(logPath(cacheDir))
	if errors.Is(err, os.ErrNotExist) {
		return Log{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the extraction log: %w", err)
	}
	log := Log{}
	if err := json.Unmarshal(data, &log); err != nil {
		return nil, fmt.Errorf("read the extraction log: %w", err)
	}
	return log, nil
}

// SaveLog writes the log.
func SaveLog(cacheDir string, log Log) error {
	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return fmt.Errorf("write the extraction log: %w", err)
	}
	path := logPath(cacheDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("write the extraction log: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write the extraction log: %w", err)
	}
	return nil
}
