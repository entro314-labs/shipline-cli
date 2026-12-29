package state

import (
	"fmt"
	"strings"
	"testing"
)

func TestNoteCountsWhatIsDoneAndListsWhatIsOpen(t *testing.T) {
	ship := Ship{Title: "Boats", Slot: "product", ShipLine: "A stranger can rent a boat."}
	for i := range 58 {
		ship.Items = append(ship.Items, Item{Lane: "done", Text: fmt.Sprintf("Finished thing %d, with the long account of how it was verified.", i)})
	}
	ship.Items = append(ship.Items,
		Item{Lane: "blocker", Text: "Payments fail on a second boat"},
		Item{Lane: "next", Text: "Reproduce the payment failure"},
	)
	note := ship.render("2026-12-23")
	if strings.Contains(note, "Finished thing") {
		t.Error("the note lists what is done")
	}
	for _, want := range []string{"- Payments fail on a second boat", "Done so far: 58.", "1. Reproduce the payment failure"} {
		if !strings.Contains(note, want) {
			t.Errorf("the note lacks %q:\n%s", want, note)
		}
	}
	if blocker, next := strings.Index(note, "Payments fail"), strings.Index(note, "Reproduce the payment"); blocker > next {
		t.Error("the next step comes before the open blockers")
	}
	// An agent keeps only the start of a long hook output in view.
	if len(note) > 2000 {
		t.Errorf("the note is %d bytes", len(note))
	}
}
