package ui

import (
	"testing"
	"time"

	"midnight-royale/internal/art"
)

// fullArtModel returns a Model with 96x72 artwork registered for every
// character in every collection, so artwork resolution can be asserted by key.
func fullArtModel() *Model {
	scene := testArt(96, 72, "▀")
	a := &Assets{Art: map[string]*art.Art{}, Faces: map[string]*art.Art{}}
	for _, ch := range Characters() {
		for i := 1; i <= 5; i++ {
			a.Art[artKey(ch.ID, i)] = scene
		}
	}
	return New(Config{Screen: "game", ReducedMotion: true, Demo: true, DisableSave: true, AdultContentAccepted: true}, a)
}

// collectionCharacters returns the character ids of one collection in order.
func collectionCharacters(id CollectionID) []string {
	var out []string
	for _, ch := range Characters() {
		if ch.Collection == id {
			out = append(out, ch.ID)
		}
	}
	return out
}

// TestEveryCharacterResolvesItsOwnCollectionAndArtwork is table-driven over all
// 36 characters in every released collection. Selecting a character by its stable
// id must resolve that exact character and its own artwork key, never a
// same-position character from the other collection.
func TestEveryCharacterResolvesItsOwnCollectionAndArtwork(t *testing.T) {
	for _, ch := range Characters() {
		t.Run(string(ch.Collection)+"/"+ch.ID, func(t *testing.T) {
			m := fullArtModel()
			m.SelectedCollection = ch.Collection
			m.goScreen("select")
			m.selectCharacterByID(ch.ID)
			got := m.character()
			if got.ID != ch.ID {
				t.Fatalf("selected %q resolves to %q (cross-collection)", ch.ID, got.ID)
			}
			if got.Collection != ch.Collection {
				t.Fatalf("%q resolved into collection %q, want %q", ch.ID, got.Collection, ch.Collection)
			}
			for stage := 1; stage <= 5; stage++ {
				if _, ok := m.Assets.Art[artKey(m.character().ID, stage)]; !ok {
					t.Fatalf("artwork key %q missing for %q", artKey(m.character().ID, stage), ch.ID)
				}
			}
			if m.characterBand() == "" {
				t.Fatalf("empty difficulty band for %q", ch.ID)
			}
		})
	}
}

// TestPaginationClampsToActiveRoster verifies page navigation stays within
// 1..N pages for each collection and no-ops at the boundaries.
func TestPaginationClampsToActiveRoster(t *testing.T) {
	for _, tc := range []struct {
		collection CollectionID
		pages      int
		first      string
		last       string
	}{
		{CollectionGrandRivieraHotel, 4, "amy", "electra"},
		{CollectionAzurePalmsResort, 4, "amber", "vivienne"},
		{CollectionStarlightLodge, 4, "sora", "lucia"},
	} {
		t.Run(string(tc.collection), func(t *testing.T) {
			m := fullArtModel()
			m.SelectedCollection = tc.collection
			m.goScreen("select")
			roster := m.roster()
			lastPage := (len(roster) - 1) / m.perPage()
			if lastPage != tc.pages-1 {
				t.Fatalf("last page = %d, want %d", lastPage, tc.pages-1)
			}
			if m.selectedIndex()/m.perPage() != 0 || m.character().ID != tc.first {
				t.Fatalf("not on first page: page=%d char=%q", m.selectedIndex()/m.perPage(), m.character().ID)
			}
			// Page forward to the last page, then one extra must no-op.
			for i := 0; i < tc.pages; i++ {
				m.pageDown()
			}
			if page := m.selectedIndex() / m.perPage(); page != lastPage {
				t.Fatalf("after paging forward, page = %d, want last %d", page, lastPage)
			}
			m.pageDown()
			if page := m.selectedIndex() / m.perPage(); page != lastPage {
				t.Fatalf("forward arrow exceeded last page: page = %d", page)
			}
			// Page back to the first page, then one extra must no-op.
			for i := 0; i < tc.pages; i++ {
				m.pageUp()
			}
			if page := m.selectedIndex() / m.perPage(); page != 0 {
				t.Fatalf("after paging back, page = %d, want 0", page)
			}
			m.pageUp()
			if page := m.selectedIndex() / m.perPage(); page != 0 {
				t.Fatalf("back arrow went below first page: page = %d", page)
			}
			if m.character().ID != tc.first {
				t.Fatalf("after paging, character = %q, want %q", m.character().ID, tc.first)
			}
		})
	}
}

// TestCollectionSwitchResetsAndClampsSelection verifies switching collection
// resets the cursor and that a stale cursor is clamped to the active roster.
func TestCollectionSwitchResetsAndClampsSelection(t *testing.T) {
	m := fullArtModel()
	m.goScreen("select")
	m.selectCharacterByID("electra") // last Grand Riviera character
	if m.character().ID != "electra" {
		t.Fatalf("electra not selected: %q", m.character().ID)
	}
	m.selectCollection(1) // Grand Riviera -> Azure Palms
	if m.SelectedCollection != CollectionAzurePalmsResort {
		t.Fatalf("collection = %q, want azure-palms-resort", m.SelectedCollection)
	}
	if m.Selected != 0 || m.character().ID != "amber" {
		t.Fatalf("selection not reset on collection change: index=%d char=%q", m.Selected, m.character().ID)
	}
	// A stale cursor must clamp to the roster, never resolve outside it.
	m.Selected = 99
	last := m.roster()[len(m.roster())-1].ID
	if m.character().ID != last {
		t.Fatalf("stale cursor resolved %q, want %q", m.character().ID, last)
	}
	if idx := m.selectedIndex(); idx != len(m.roster())-1 {
		t.Fatalf("selectedIndex = %d, want %d", idx, len(m.roster())-1)
	}
	m.Selected = -5
	if m.character().ID != "amber" {
		t.Fatalf("negative cursor resolved %q, want amber", m.character().ID)
	}
}

// TestDoubleClickAndEnterOpenSameCharacter verifies mouse double-click and
// Enter both open the exact same Azure character.
func TestDoubleClickAndEnterOpenSameCharacter(t *testing.T) {
	for _, id := range collectionCharacters(CollectionAzurePalmsResort) {
		t.Run(id, func(t *testing.T) {
			now := time.Now()
			// Enter path
			m := fullArtModel()
			m.SelectedCollection = CollectionAzurePalmsResort
			m.goScreen("select")
			m.selectCharacterByID(id)
			m.key("enter")
			enterScreen, enterChar := m.Screen, m.character().ID
			// Double-click path
			m2 := fullArtModel()
			m2.SelectedCollection = CollectionAzurePalmsResort
			m2.goScreen("select")
			m2.selectCharacterByID(id)
			m2.clickHit("character:"+id, now)
			m2.clickHit("character:"+id, now.Add(100*time.Millisecond))
			if m2.Screen != enterScreen || m2.character().ID != enterChar {
				t.Fatalf("double-click (%q/%q) != Enter (%q/%q)", m2.character().ID, m2.Screen, enterChar, enterScreen)
			}
			if enterChar != id {
				t.Fatalf("Enter resolved %q, want %q", enterChar, id)
			}
		})
	}
}

// TestAzureCharactersNeverResolveIntoGrandRiviera is the explicit regression
// guard for the reported bug (opening Azure Celeste displayed Grand Riviera
// Ruby): every Azure selection must stay inside the Azure roster.
func TestAzureCharactersNeverResolveIntoGrandRiviera(t *testing.T) {
	for _, id := range collectionCharacters(CollectionAzurePalmsResort) {
		t.Run(id, func(t *testing.T) {
			m := fullArtModel()
			m.SelectedCollection = CollectionAzurePalmsResort
			m.goScreen("select")
			m.selectCharacterByID(id)
			if m.character().Collection != CollectionAzurePalmsResort {
				t.Fatalf("%q resolved into %q (Grand Riviera leak)", id, m.character().Collection)
			}
			// artwork key must be the Azure character's own, not a Grand
			// Riviera character at the same roster position.
			key := artKey(m.character().ID, 1)
			if key != id+"01" {
				t.Fatalf("artwork key %q, want %q", key, id+"01")
			}
		})
	}
}
