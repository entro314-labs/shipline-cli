// Package state is what the sidecar keeps on the machine so that the session hook and the
// reminder work without the network: which folders belong to which project, and the working
// state of each project that holds a slot. It holds none of the owner's answers.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/entro314-labs/shipline-cli/internal/scan"
)

// Project maps a project to its folders.
type Project struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Status  string   `json:"status"`
	Slot    *string  `json:"slot"`
	Folders []string `json:"folders"`
}

// Item is one entry in a lane.
type Item struct {
	ID           string  `json:"id"`
	Lane         string  `json:"lane"`
	Text         string  `json:"text"`
	SnoozedUntil *string `json:"snoozedUntil"`
	LowEnergy    bool    `json:"lowEnergy"`
}

// Ship is the working state of a project that holds a slot.
type Ship struct {
	Slug       string  `json:"slug"`
	Title      string  `json:"title"`
	Slot       string  `json:"slot"`
	ShipLine   string  `json:"shipLine"`
	AfterLine  *string `json:"afterLine"`
	OutOfScope string  `json:"outOfScope"`
	// LastHandoff is what the last work session wrote at its end, or nil.
	LastHandoff *string `json:"lastHandoff"`
	// SnoozedUntil is the day (YYYY-MM-DD) the owner set the project aside until, or nil.
	SnoozedUntil *string `json:"snoozedUntil"`
	Items        []Item  `json:"items"`
}

// State is the answer of GET /api/state.
type State struct {
	GeneratedAt string    `json:"generatedAt"`
	Projects    []Project `json:"projects"`
	Ships       []Ship    `json:"ships"`
	// LastCheckIn is the owner's most recent daily check-in, or nil.
	LastCheckIn *CheckIn `json:"lastCheckIn"`
	// RemindSnoozedUntil is the moment (RFC 3339) until which the daily reminder stays quiet, or nil.
	RemindSnoozedUntil *string `json:"remindSnoozedUntil"`
}

// CheckIn is one day's check-in: the local day and the step the owner picked.
type CheckIn struct {
	Day  string `json:"day"`
	Step string `json:"step"`
}

// Load reads the cached state. A missing cache is reported as (nil, nil): there is simply
// nothing to say yet.
func Load(cacheDir string) (*State, error) {
	path := filepath.Join(cacheDir, "state.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	return &st, nil
}

// Save writes the cache, readable by the owner only.
func Save(cacheDir string, st *State) error {
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", cacheDir, err)
	}
	data, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return fmt.Errorf("encode the state: %w", err)
	}
	path := filepath.Join(cacheDir, "state.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// ProjectFor returns the project a folder belongs to, or nil.
func (s *State) ProjectFor(folder string) *Project {
	for i := range s.Projects {
		if slices.Contains(s.Projects[i].Folders, folder) {
			return &s.Projects[i]
		}
	}
	return nil
}

func (s *State) shipFor(slug string) *Ship {
	for i := range s.Ships {
		if s.Ships[i].Slug == slug {
			return &s.Ships[i]
		}
	}
	return nil
}

func (sh *Ship) lane(name, today string) []Item {
	var items []Item
	for _, item := range sh.Items {
		if item.Lane == name && (item.SnoozedUntil == nil || *item.SnoozedUntil <= today) {
			items = append(items, item)
		}
	}
	return items
}

// NextStep is the first of a ship's next steps, or "" when it has none.
func (sh *Ship) NextStep(today string) string {
	if next := sh.lane("next", today); len(next) > 0 {
		return next[0].Text
	}
	return ""
}

// resolved is path with its symbolic links followed, so that a root added as ~/code and a session
// started in /private/…/code (macOS) are compared as the same place. A path that does not exist
// is only cleaned.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

// FolderUnder returns the project folder that dir sits in, by the name scan.Folders gives it: the
// first path element below one of the roots. ok is false when dir is in none of them, is a root
// itself, or sits in a folder the scan leaves out (hidden, underscored, node_modules).
//
// A linked git worktree counts as the repository it was made from, wherever it is. Symbolic links
// are followed on both sides. When roots are nested, the deepest one that holds dir decides. A
// root that cannot be read leaves the plain name; the sync reports such a root.
func FolderUnder(dir string, roots []string) (folder string, ok bool) {
	if main := scan.MainWorktree(dir); main != "" {
		dir = main
	}
	dir = resolved(dir)
	sep := string(filepath.Separator)
	root, rel, depth := "", "", -1
	for _, candidate := range roots {
		real := resolved(candidate)
		below, err := filepath.Rel(real, dir)
		if err != nil || below == "." || below == ".." || strings.HasPrefix(below, ".."+sep) {
			continue
		}
		if len(real) > depth {
			root, rel, depth = candidate, below, len(real)
		}
	}
	if depth < 0 {
		return "", false
	}
	first, _, _ := strings.Cut(rel, sep)
	if strings.HasPrefix(first, ".") || strings.HasPrefix(first, "_") || first == "node_modules" {
		return "", false
	}
	if found, err := scan.Folders(roots); err == nil {
		path := filepath.Join(root, first)
		if at := slices.IndexFunc(found, func(f scan.Found) bool { return f.Path == path }); at >= 0 {
			return found[at].Name, true
		}
	}
	return first, true
}

const activeRules = `How to use this when a person is present in the session (in an unattended or scripted run, treat it as background and do not act on it):
- Open by telling the owner the ship line and the next step, in two lines.
- If the owner asks for work listed under "Out of scope", or work that does not move toward the ship line, pause once and ask: parking lot, or change the ship line? Then do what they choose. Do not block.
- At the end of the session, offer /shipline-handoff.`

// Render writes a ship's working state as Markdown: what is open, in the order a session needs it.
func (sh *Ship) Render() string { return sh.render(time.Now().Local().Format(time.DateOnly)) }

func (sh *Ship) render(today string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n## Ship line\n\n%s\n", sh.Title, orNone(sh.ShipLine, "None: the sandbox slot has no ship line."))
	if sh.AfterLine != nil && *sh.AfterLine != "" {
		fmt.Fprintf(&b, "\nAfter the line: %s\n", *sh.AfterLine)
	}
	// What is done is counted and not listed: a project near its line has dozens, and a note that
	// opens with them is cut off by the agent before it reaches the next step.
	b.WriteString("\n## Open blockers\n\n")
	blockers, done := sh.lane("blocker", today), sh.lane("done", today)
	if len(blockers) == 0 {
		b.WriteString("None.\n")
	}
	for _, item := range blockers {
		fmt.Fprintf(&b, "- %s\n", item.Text)
	}
	if len(done) > 0 {
		fmt.Fprintf(&b, "\nDone so far: %d.\n", len(done))
	}
	if strings.TrimSpace(sh.OutOfScope) != "" {
		b.WriteString("\n## Out of scope until the line is crossed\n\n")
		for line := range strings.SplitSeq(sh.OutOfScope, "\n") {
			if strings.TrimSpace(line) != "" {
				fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(line))
			}
		}
	}
	b.WriteString("\n## Next step\n\n")
	next := sh.lane("next", today)
	if len(next) == 0 {
		b.WriteString("None yet.\n")
	}
	for i, item := range next {
		suffix := ""
		if item.LowEnergy {
			suffix = " Low energy."
		}
		fmt.Fprintf(&b, "%d. %s%s\n", i+1, item.Text, suffix)
	}
	if parking := sh.lane("parking", today); len(parking) > 0 {
		b.WriteString("\n## Parking lot\n\n")
		for _, item := range parking {
			fmt.Fprintf(&b, "- %s\n", item.Text)
		}
	}
	if sh.LastHandoff != nil && strings.TrimSpace(*sh.LastHandoff) != "" {
		fmt.Fprintf(&b, "\n## Last handoff\n\n%s\n", strings.TrimSpace(*sh.LastHandoff))
	}
	if inbox := sh.lane("inbox", today); len(inbox) > 0 {
		fmt.Fprintf(&b, "\n## Inbox\n\n%d found by the agent and not yet accepted.\n", len(inbox))
	}
	return strings.TrimRight(b.String(), "\n")
}

func orNone(text, fallback string) string {
	if strings.TrimSpace(text) == "" {
		return fallback
	}
	return text
}

// Note is what a session started in a project folder should be told (see FolderUnder for which
// folder a working directory is in).
//
// In a folder of a project that holds a slot it is the working state with how to use it; in any
// other project folder it is one short note naming the slots. It runs in every session, headless
// ones included, so its wording is conditional on a person being present.
func (s *State) Note(folder string, now time.Time) string {
	note := s.note(folder, now.Local().Format(time.DateOnly))
	if s.LastCheckIn == nil || s.LastCheckIn.Day != now.Local().Format("2006-01-02") {
		note += "\nNo check-in is recorded for today. If a person is present, offer /shipline-today once; it takes two minutes."
	}
	if stale := s.staleLine(now); stale != "" {
		note += "\n" + stale
	}
	return note
}

// StaleAfter is how old the cache may be before the note says so.
const StaleAfter = 24 * time.Hour

// staleLine warns when the cache is old: a next step quoted from last week may already be done.
func (s *State) staleLine(now time.Time) string {
	synced, err := time.Parse(time.RFC3339, s.GeneratedAt)
	if err != nil || now.Sub(synced) <= StaleAfter {
		return ""
	}
	return fmt.Sprintf("This was last synced on %s and may be out of date. Run `shipline sync`.", synced.Local().Format("2 January 2006"))
}

func (s *State) note(folder, today string) string {
	project := s.ProjectFor(folder)
	if project != nil && project.Status == "active" {
		ship := s.shipFor(project.Slug)
		if ship == nil {
			return fmt.Sprintf("Shipping: %s holds a slot, but its working state has not been synced. Run `shipline sync`.", project.Title)
		}
		return fmt.Sprintf("Shipping: this folder belongs to %s, which holds the %s slot. Its working state, from Shipline, is shown below.\n\n%s\n\n%s",
			ship.Title, ship.Slot, activeRules, ship.render(today))
	}

	var lines []string
	if project != nil {
		lines = append(lines, fmt.Sprintf("Shipping note: %s is marked %s in Shipline.", project.Title, project.Status))
	} else {
		lines = append(lines, fmt.Sprintf("Shipping note: %s is not a project in Shipline yet. /shipline-project in a session, or `shipline project` in this folder, adds it to the queue.", folder))
	}
	if len(s.Ships) == 0 {
		lines = append(lines, "No project holds a slot.")
	}
	for _, ship := range s.Ships {
		if step := ship.NextStep(today); step != "" {
			lines = append(lines, fmt.Sprintf("The %s slot is held by %s. Next step there: %s", ship.Slot, ship.Title, step))
		} else {
			lines = append(lines, fmt.Sprintf("The %s slot is held by %s.", ship.Slot, ship.Title))
		}
	}
	lines = append(lines, "If a person is present in this session, tell them this in one line before starting, once; do not block and do not repeat it. In an unattended or scripted run, ignore this note.")
	lines = append(lines, "If they would rather not see it here for a while, they can run `shipline snooze note 1d` or `1w` in this folder.")
	return strings.Join(lines, "\n")
}

// HandoffDue says whether a session that ends in a project folder has a handoff still to write:
// the folder's project holds a slot, and its last handoff does not carry today's date (a handoff
// opens with the day it was written, as /shipline-handoff writes it). title is the project's.
func (s *State) HandoffDue(folder, today string) (title string, due bool) {
	project := s.ProjectFor(folder)
	if project == nil || project.Status != "active" {
		return "", false
	}
	ship := s.shipFor(project.Slug)
	if ship == nil {
		return "", false
	}
	written := ship.LastHandoff != nil && strings.Contains(*ship.LastHandoff, today)
	return ship.Title, !written
}

// Reminder is the daily reminder in one line, as the notification shows it: the first project in
// a slot and its next step, nothing else. No streaks and no count of missed days, so a skipped
// week costs nothing. A project the owner set aside is left out, and ok is false when that leaves
// nothing to say.
func (s *State) Reminder(now time.Time) (headline string, ok bool) {
	if len(s.Ships) == 0 {
		return "No project holds a slot.", true
	}
	today := now.Local().Format("2006-01-02")
	for _, ship := range s.Ships {
		if ship.SnoozedUntil != nil && *ship.SnoozedUntil > today {
			continue
		}
		if step := ship.NextStep(today); step != "" {
			return fmt.Sprintf("%s: %s", ship.Title, step), true
		}
		return fmt.Sprintf("%s: no next step yet", ship.Title), true
	}
	return "", false
}

// remindUntil is the moment the reminder is quiet until, when one is set and readable.
func (s *State) remindUntil() (time.Time, bool) {
	if s.RemindSnoozedUntil == nil {
		return time.Time{}, false
	}
	until, err := time.Parse(time.RFC3339, *s.RemindSnoozedUntil)
	return until, err == nil
}

// RemindQuiet says whether the owner asked the reminder to stay quiet at now.
func (s *State) RemindQuiet(now time.Time) bool {
	until, ok := s.remindUntil()
	return ok && now.Before(until)
}

// RemindAgain says whether a snooze has just run out and the reminder should be shown once more:
// its quiet ended today, after the hour the reminder normally fires, and it was not shown for
// this snooze yet (shown is the value last passed back). A quiet that ends on a later day needs
// nothing: that day's own reminder comes at its usual time. The returned key is what to remember.
func (s *State) RemindAgain(now time.Time, hour, minute int, shown string) (key string, due bool) {
	until, ok := s.remindUntil()
	if !ok || now.Before(until) || *s.RemindSnoozedUntil == shown {
		return "", false
	}
	local, end := now.Local(), until.Local()
	usual := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, local.Location())
	sameDay := end.Year() == local.Year() && end.YearDay() == local.YearDay()
	return *s.RemindSnoozedUntil, sameDay && end.After(usual)
}

// FolderCommits is how many commits a project folder had in a period.
type FolderCommits struct {
	Folder  string
	Commits int
}

// Drift says in one sentence where the commits of a period went: the projects in a slot against
// everything else, naming the three busiest other folders with their status. The counts are
// facts about attention and carry no judgement.
func (s *State) Drift(counts []FolderCommits, days int) string {
	span := "the last day"
	if days != 1 {
		span = fmt.Sprintf("the last %d days", days)
	}
	inSlot := map[string]bool{}
	var parts []string
	for _, ship := range s.Ships {
		own := 0
		if project := s.projectBySlug(ship.Slug); project != nil {
			for _, count := range counts {
				if slices.Contains(project.Folders, count.Folder) {
					own += count.Commits
					inSlot[count.Folder] = true
				}
			}
		}
		parts = append(parts, fmt.Sprintf("%s (%s slot) %d", ship.Title, ship.Slot, own))
	}
	var others []FolderCommits
	elsewhere := 0
	for _, count := range counts {
		if !inSlot[count.Folder] && count.Commits > 0 {
			others = append(others, count)
			elsewhere += count.Commits
		}
	}
	slices.SortStableFunc(others, func(a, b FolderCommits) int {
		if a.Commits != b.Commits {
			return b.Commits - a.Commits
		}
		return strings.Compare(a.Folder, b.Folder)
	})
	head := "no project holds a slot"
	if len(parts) > 0 {
		head = strings.Join(parts, "; ")
	}
	tail := fmt.Sprintf("elsewhere %d", elsewhere)
	if len(others) > 0 {
		var top []string
		for _, count := range others[:min(3, len(others))] {
			status := "no project"
			if project := s.ProjectFor(count.Folder); project != nil {
				status = project.Status
			}
			top = append(top, fmt.Sprintf("%s %d (%s)", count.Folder, count.Commits, status))
		}
		tail += ", most in " + strings.Join(top, ", ")
	}
	return fmt.Sprintf("Commits in %s: %s; %s.", span, head, tail)
}

func (s *State) projectBySlug(slug string) *Project {
	for i := range s.Projects {
		if s.Projects[i].Slug == slug {
			return &s.Projects[i]
		}
	}
	return nil
}
