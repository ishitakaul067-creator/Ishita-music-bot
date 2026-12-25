package queue

import "testing"

func TestPushAdvanceAndClear(t *testing.T) {
	m := New()
	first := Song{Title: "First", URL: "https://example.com/1"}
	second := Song{Title: "Second", URL: "https://example.com/2"}
	if got := m.Push(-100, first); got != 1 { t.Fatalf("first position = %d, want 1", got) }
	if got := m.Push(-100, second); got != 2 { t.Fatalf("second position = %d, want 2", got) }
	current, ok := m.Current(-100)
	if !ok || current.URL != first.URL { t.Fatal("Current did not return first song") }
	next, ok := m.Advance(-100)
	if !ok || next.URL != second.URL { t.Fatal("Advance did not return second song") }
	if _, ok := m.Advance(-100); ok { t.Fatal("Advance should report empty queue") }
	if got := m.List(-100); len(got) != 0 { t.Fatalf("queue length = %d, want 0", len(got)) }
}

func TestSnapshotRestoreIsIndependent(t *testing.T) {
	m := New()
	m.Push(-200, Song{Title: "Saved", URL: "https://example.com/saved"})
	snapshot := m.Snapshot()
	restored := New()
	restored.Restore(snapshot)
	snapshot[-200][0].Title = "Mutated snapshot"
	current, ok := restored.Current(-200)
	if !ok || current.Title != "Saved" { t.Fatal("restored queue changed when snapshot was mutated") }
}

func TestRemoveAtAndMoveToNext(t *testing.T) {
	m := New()
	for _, title := range []string{"Current", "A", "B"} { m.Push(-300, Song{Title: title, URL: title}) }
	if _, ok := m.RemoveAt(-300, 0); ok { t.Fatal("RemoveAt must not remove current song") }
	if removed, ok := m.RemoveAt(-300, 2); !ok || removed.Title != "B" { t.Fatal("RemoveAt did not remove requested queued song") }
	if moved, ok := m.MoveToNext(-300, 1); !ok || moved.Title != "A" { t.Fatal("MoveToNext did not move song A") }
	got := m.List(-300)
	if len(got) != 2 || got[0].Title != "Current" || got[1].Title != "A" { t.Fatalf("unexpected queue order: %#v", got) }
}
