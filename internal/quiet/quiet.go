// Package quiet is what the owner asked this machine to stay silent about, and for how long:
// the off-slot note of the session hook, per project folder. It lives beside the config and is
// read by the hook, which must work without the network.
package quiet

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Notes maps a project folder to the moment until which its off-slot note stays quiet.
type Notes map[string]time.Time

func path(dir string) string { return filepath.Join(dir, "quiet.json") }

// Load reads the file. A missing file is an empty set.
func Load(dir string) (Notes, error) {
	data, err := os.ReadFile(path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return Notes{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path(dir), err)
	}
	notes := Notes{}
	if err := json.Unmarshal(data, &notes); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path(dir), err)
	}
	return notes, nil
}

// Save writes the file, dropping entries whose time has passed.
func Save(dir string, notes Notes, now time.Time) error {
	kept := Notes{}
	for folder, until := range notes {
		if until.After(now) {
			kept[folder] = until
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the quiet list: %w", err)
	}
	if err := os.WriteFile(path(dir), append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path(dir), err)
	}
	return nil
}

// Quiet says whether a folder's note is silenced at now.
func (n Notes) Quiet(folder string, now time.Time) bool {
	until, ok := n[folder]
	return ok && until.After(now)
}

// onceWindow is how long a session's note counts as just said. Hooks registered twice for one
// event run within the same second; the next real start of the same session (after a compaction)
// comes minutes later at the earliest.
const onceWindow = 20 * time.Second

// Once says whether the note of a session may be printed now: true for the first hook to ask,
// false for another that asks within the next few seconds. An agent can end up with the session
// hook registered twice (by its plugin and by a setup command, or in two settings files), and
// each would otherwise say everything again. A session without an id is always answered true.
// It keeps one empty file per session under cacheDir, and removes those older than a day.
func Once(cacheDir, session string, now time.Time) bool {
	return claim(cacheDir, session, onceWindow, now)
}

// First says whether something is happening for the first time in a session: true once, then
// false for as long as the session's mark is kept (a day). The handoff reminder uses it, so a
// session is reminded once and never again. A session without an id is always answered true.
func First(cacheDir, session, what string, now time.Time) bool {
	if session == "" {
		return true
	}
	return claim(cacheDir, what+":"+session, 24*time.Hour, now)
}

// claim makes the mark of a key, and says whether it made it: false while a mark younger than
// window is already there.
func claim(cacheDir, session string, window time.Duration, now time.Time) bool {
	if session == "" {
		return true
	}
	dir := filepath.Join(cacheDir, "hooks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return true
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}
	sum := sha256.Sum256([]byte(session))
	mark := filepath.Join(dir, hex.EncodeToString(sum[:16]))
	// Creating the file is the claim: of two hooks started together, exactly one creates it.
	for range 2 {
		file, err := os.OpenFile(mark, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = file.Close()
			return true
		}
		if info, err := os.Stat(mark); err == nil && now.Sub(info.ModTime()) < window {
			return false
		}
		// Left by an earlier start of this session.
		_ = os.Remove(mark)
	}
	return true
}

// Until turns a span as the owner types it into a moment: "2h", "3d", "1w", or "tomorrow",
// which is the next local midnight. Nothing longer than two weeks: a snooze has an end.
func Until(span string, now time.Time) (time.Time, error) {
	bad := fmt.Errorf("%q is not a span: use a number of hours, days or weeks such as 2h, 3d or 1w, or tomorrow", span)
	if span == "tomorrow" {
		local := now.Local()
		return time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, local.Location()), nil
	}
	if len(span) < 2 {
		return time.Time{}, bad
	}
	count, err := strconv.Atoi(strings.TrimSpace(span[:len(span)-1]))
	if err != nil || count < 1 {
		return time.Time{}, bad
	}
	var length time.Duration
	switch span[len(span)-1] {
	case 'h':
		length = time.Duration(count) * time.Hour
	case 'd':
		length = time.Duration(count) * 24 * time.Hour
	case 'w':
		length = time.Duration(count) * 7 * 24 * time.Hour
	default:
		return time.Time{}, bad
	}
	if length > 14*24*time.Hour {
		return time.Time{}, fmt.Errorf("%q is longer than two weeks, the most a snooze can be", span)
	}
	return now.Add(length), nil
}
