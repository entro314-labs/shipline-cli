package state

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// synced is the moment the fixture state was generated: a note built then is fresh.
var synced = time.Date(2026, 11, 22, 21, 0, 0, 0, time.UTC)

func fixture() *State {
	product := "product"
	after := "Show it to three people."
	return &State{
		GeneratedAt: "2026-11-22T21:00:00.000Z",
		Projects: []Project{
			{Slug: "app", Title: "App", Status: "active", Slot: &product, Folders: []string{"app", "app-site"}},
			{Slug: "toy", Title: "Toy", Status: "hobby", Folders: []string{"toy"}},
		},
		Ships: []Ship{{
			Slug: "app", Title: "App", Slot: "product",
			ShipLine: "A visible download link.", AfterLine: &after, OutOfScope: "New features\nRefactors",
			Items: []Item{
				{ID: "1", Lane: "done", Text: "Sign-in works"},
				{ID: "2", Lane: "blocker", Text: "No download link"},
				{ID: "3", Lane: "next", Text: "Run the site locally.", LowEnergy: true},
				{ID: "4", Lane: "next", Text: "Add the link."},
				{ID: "5", Lane: "parking", Text: "Dark mode"},
				{ID: "6", Lane: "inbox", Text: "Crash on resume"},
			},
		}},
	}
}

func TestNoteInAFolderOfTheActiveProject(t *testing.T) {
	root := filepath.FromSlash("/code")
	for _, dir := range []string{"/code/app", "/code/app-site/src/lib"} {
		note := fixture().Note(filepath.FromSlash(dir), []string{root}, synced)
		for _, want := range []string{
			"belongs to App, which holds the product slot",
			"parking lot, or change the ship line?",
			"## Ship line\n\nA visible download link.",
			"After the line: Show it to three people.",
			"- [x] Sign-in works\n- [ ] No download link",
			"- New features\n- Refactors",
			"1. Run the site locally. Low energy.\n2. Add the link.",
			"## Parking lot\n\n- Dark mode",
			"1 found by the agent and not yet accepted.",
		} {
			if !strings.Contains(note, want) {
				t.Errorf("%s: note lacks %q\n%s", dir, want, note)
			}
		}
	}
}

func TestNoteInAnotherProjectIsShort(t *testing.T) {
	note := fixture().Note(filepath.FromSlash("/code/toy"), []string{filepath.FromSlash("/code")}, synced)
	want := "Shipping note: Toy is marked hobby in Shipline.\nThe product slot is held by App. Next step there: Run the site locally.\n"
	if !strings.HasPrefix(note, want) {
		t.Fatalf("got:\n%s", note)
	}
	if strings.Contains(note, "download link") || !strings.Contains(note, "In an unattended or scripted run, ignore this note.") {
		t.Fatalf("got:\n%s", note)
	}
}

func TestNoteForAFolderThatIsNoProject(t *testing.T) {
	note := fixture().Note(filepath.FromSlash("/code/loose"), []string{filepath.FromSlash("/code")}, synced)
	if !strings.HasPrefix(note, "Shipping note: loose is not a project in Shipline yet.") {
		t.Fatalf("got:\n%s", note)
	}
}

func TestNoteIsSilentOutsideTheRootsAndInToolingFolders(t *testing.T) {
	roots := []string{filepath.FromSlash("/code")}
	for _, dir := range []string{"/elsewhere/app", "/code", "/code/_shipping", "/code/.git", "/"} {
		if note := fixture().Note(filepath.FromSlash(dir), roots, synced); note != "" {
			t.Errorf("%s: expected silence, got %q", dir, note)
		}
	}
}

func TestNoteWhenNothingHoldsASlot(t *testing.T) {
	st := &State{Projects: []Project{{Slug: "toy", Title: "Toy", Status: "hobby", Folders: []string{"toy"}}}}
	note := st.Note(filepath.FromSlash("/code/toy"), []string{filepath.FromSlash("/code")}, synced)
	if !strings.Contains(note, "No project holds a slot.") {
		t.Fatalf("got:\n%s", note)
	}
}

func TestReminder(t *testing.T) {
	headline, detail, ok := fixture().Reminder(synced)
	if !ok || headline != "App: Run the site locally." || detail != "" {
		t.Fatalf("headline %q detail %q ok %v", headline, detail, ok)
	}
	headline, _, ok = (&State{}).Reminder(synced)
	if !ok || headline != "No project holds a slot." {
		t.Fatalf("headline %q ok %v", headline, ok)
	}
}

func TestReminderLeavesOutAProjectSetAside(t *testing.T) {
	st := fixture()
	later := synced.Local().AddDate(0, 0, 3).Format("2006-01-02")
	st.Ships[0].SnoozedUntil = &later
	if _, _, ok := st.Reminder(synced); ok {
		t.Fatal("a reminder about a snoozed project")
	}
	if _, _, ok := st.Reminder(synced.AddDate(0, 0, 4)); !ok {
		t.Fatal("the snooze did not end by itself")
	}
}

func TestRemindQuietAndAgain(t *testing.T) {
	st := fixture()
	at := func(hour, minute int) time.Time { return time.Date(2026, 11, 23, hour, minute, 0, 0, time.Local) }
	if st.RemindQuiet(at(13, 0)) {
		t.Fatal("quiet without a snooze")
	}
	until := at(15, 5).Format(time.RFC3339)
	st.RemindSnoozedUntil = &until
	if !st.RemindQuiet(at(13, 0)) || st.RemindQuiet(at(15, 6)) {
		t.Fatal("quiet until 15:05 only")
	}
	// Before the end: nothing. After it, once; then never again for the same snooze.
	if _, due := st.RemindAgain(at(15, 0), 13, 0, ""); due {
		t.Fatal("again before the snooze ended")
	}
	key, due := st.RemindAgain(at(15, 30), 13, 0, "")
	if !due || key != until {
		t.Fatalf("key %q due %v", key, due)
	}
	if _, due := st.RemindAgain(at(16, 0), 13, 0, key); due {
		t.Fatal("shown twice for one snooze")
	}
	// A quiet that ends at midnight asks for nothing: the next day's reminder comes as usual.
	midnight := time.Date(2026, 11, 24, 0, 0, 0, 0, time.Local).Format(time.RFC3339)
	st.RemindSnoozedUntil = &midnight
	if _, due := st.RemindAgain(time.Date(2026, 11, 24, 9, 0, 0, 0, time.Local), 13, 0, ""); due {
		t.Fatal("again after a quiet that ended before the usual hour")
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	if st, err := Load(dir); st != nil || err != nil {
		t.Fatalf("a missing cache should be (nil, nil), got %v, %v", st, err)
	}
	if err := Save(dir, fixture()); err != nil {
		t.Fatal(err)
	}
	st, err := Load(dir)
	if err != nil || st == nil || len(st.Ships) != 1 || st.Ships[0].NextStep() != "Run the site locally." {
		t.Fatalf("round trip failed: %v %+v", err, st)
	}
}

func TestNoteSaysWhenTheCacheIsOld(t *testing.T) {
	roots := []string{filepath.FromSlash("/code")}
	fresh := fixture().Note(filepath.FromSlash("/code/toy"), roots, synced.Add(23*time.Hour))
	if strings.Contains(fresh, "last synced") {
		t.Fatalf("a day-old cache is not stale yet:\n%s", fresh)
	}
	old := fixture().Note(filepath.FromSlash("/code/toy"), roots, synced.Add(72*time.Hour))
	if !strings.Contains(old, "may be out of date. Run `shipline sync`.") {
		t.Fatalf("a three-day-old cache should say so:\n%s", old)
	}
	if out := fixture().Note(filepath.FromSlash("/elsewhere"), roots, synced.Add(72*time.Hour)); out != "" {
		t.Fatalf("outside the roots it stays silent even when stale: %q", out)
	}
}

func TestNoteMentionsAMissingCheckInOnlyUntilTodayHasOne(t *testing.T) {
	roots := []string{filepath.FromSlash("/code")}
	st := fixture()
	without := st.Note(filepath.FromSlash("/code/toy"), roots, synced)
	if !strings.Contains(without, "No check-in is recorded for today.") {
		t.Fatalf("got:\n%s", without)
	}
	st.LastCheckIn = &CheckIn{Day: synced.Local().Format("2006-01-02"), Step: "Run it."}
	if with := st.Note(filepath.FromSlash("/code/toy"), roots, synced); strings.Contains(with, "No check-in") {
		t.Fatalf("got:\n%s", with)
	}
}

func TestRenderIncludesTheLastHandoff(t *testing.T) {
	st := fixture()
	handoff := "2026-11-22. Added the link."
	st.Ships[0].LastHandoff = &handoff
	if out := st.Ships[0].Render(); !strings.Contains(out, "## Last handoff\n\n2026-11-22. Added the link.") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestDrift(t *testing.T) {
	counts := []FolderCommits{{"app", 1}, {"app-site", 2}, {"toy", 5}, {"loose", 5}, {"idle", 0}, {"busy", 9}}
	got := fixture().Drift(counts, 1)
	want := "Commits in the last day: App (product slot) 3; elsewhere 19, most in busy 9 (no project), loose 5 (no project), toy 5 (hobby)."
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := (&State{}).Drift(nil, 7); got != "Commits in the last 7 days: no project holds a slot; elsewhere 0." {
		t.Fatalf("got %s", got)
	}
}
