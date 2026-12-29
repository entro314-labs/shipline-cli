package state

import "testing"

func TestHandoffDue(t *testing.T) {
	today, older := "2026-12-23. Closed payments. Moved toward the line.", "2026-12-20 night. Fixed search."
	slot := "product"
	st := State{
		Projects: []Project{
			{Slug: "boats", Title: "Boats", Status: "active", Slot: &slot, Folders: []string{"boats"}},
			{Slug: "kites", Title: "Kites", Status: "queue", Folders: []string{"kites"}},
		},
		Ships: []Ship{{Slug: "boats", Title: "Boats", Slot: "product"}},
	}
	if title, due := st.HandoffDue("boats", "2026-12-23"); !due || title != "Boats" {
		t.Errorf("no handoff yet: got %q, %v", title, due)
	}
	st.Ships[0].LastHandoff = &older
	if _, due := st.HandoffDue("boats", "2026-12-23"); !due {
		t.Error("a handoff of another day counted as today's")
	}
	st.Ships[0].LastHandoff = &today
	if _, due := st.HandoffDue("boats", "2026-12-23"); due {
		t.Error("today's handoff is written, and one is still asked for")
	}
	for _, folder := range []string{"kites", "elsewhere"} {
		if _, due := st.HandoffDue(folder, "2026-12-23"); due {
			t.Errorf("%s holds no slot and was reminded", folder)
		}
	}
}
