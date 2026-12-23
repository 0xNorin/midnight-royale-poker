package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/art"
)

// collectionModel returns a Model parked on the collection selector with all
// five collection assets present, sized to the 100x35 minimum.
func collectionModel() *Model {
	a := fixture().Assets
	a.Collections = map[string]*art.Art{}
	for _, key := range []string{
		"grand-riviera-hotel-collection",
		"azure-palms-resort-collection-available",
		"starlight-lodge-collection-available",
	} {
		a.Collections[key] = testArt(collectionColumns-2, collectionRows-2, "▀")
	}
	m := New(Config{Screen: "collection", DisableSave: true, AdultContentAccepted: true}, a)
	m.resize(100, 35)
	return m
}

func TestCollectionCatalogOrderAndIDs(t *testing.T) {
	cols := Collections()
	if len(cols) != 3 {
		t.Fatalf("catalog length = %d, want 3", len(cols))
	}
	wantOrder := []CollectionID{CollectionGrandRivieraHotel, CollectionAzurePalmsResort, CollectionStarlightLodge}
	wantNames := []string{"Grand Riviera Hotel Collection", "The Azure Palms Resort Collection", "The Starlight Lodge Collection"}
	seen := map[CollectionID]bool{}
	for i, c := range cols {
		if c.ID != wantOrder[i] {
			t.Fatalf("catalog[%d].ID = %q, want %q", i, c.ID, wantOrder[i])
		}
		if c.Name != wantNames[i] {
			t.Fatalf("catalog[%d].Name = %q, want %q", i, c.Name, wantNames[i])
		}
		if seen[c.ID] {
			t.Fatalf("duplicate collection ID %q", c.ID)
		}
		seen[c.ID] = true
	}
}

func TestOpponentsBelongToReleasedCollections(t *testing.T) {
	gr, ap, sl := 0, 0, 0
	for _, ch := range Characters() {
		switch ch.Collection {
		case CollectionGrandRivieraHotel:
			gr++
		case CollectionAzurePalmsResort:
			ap++
		case CollectionStarlightLodge:
			sl++
		default:
			t.Fatalf("opponent %q belongs to unknown collection %q", ch.ID, ch.Collection)
		}
	}
	if gr != 12 || ap != 12 || sl != 12 {
		t.Fatalf("collection split = %d GR / %d AP / %d SL, want 12 / 12 / 12", gr, ap, sl)
	}
}

func TestOpponentIDsAndOrderUnchanged(t *testing.T) {
	got := Characters()
	wantIDs := []string{"amy", "chloe", "ruby", "jenny", "sophie", "vanessa", "candy", "roxanne", "tiffany", "scarlett", "victoria", "electra", "amber", "bianca", "celeste", "elena", "leila", "maren", "marina", "nadia", "priya", "simone", "talia", "vivienne", "sora", "yasmin", "amara", "elise", "noura", "solveig", "leona", "valentina", "nadja", "imani", "samira", "lucia"}
	if len(got) != len(wantIDs) {
		t.Fatalf("opponent count = %d, want %d", len(got), len(wantIDs))
	}
	for i, ch := range got {
		if ch.ID != wantIDs[i] {
			t.Fatalf("opponent[%d].ID = %q, want %q", i, ch.ID, wantIDs[i])
		}
	}
}

func TestCollectionNavigationWraps(t *testing.T) {
	m := collectionModel()
	if m.SelectedCollection != CollectionGrandRivieraHotel {
		t.Fatalf("default collection = %q", m.SelectedCollection)
	}
	m.key("right")
	if m.SelectedCollection != CollectionAzurePalmsResort {
		t.Fatalf("right -> %q, want azure-palms-resort", m.SelectedCollection)
	}
	m.key("right")
	if m.SelectedCollection != CollectionStarlightLodge {
		t.Fatalf("right -> %q, want starlight-lodge", m.SelectedCollection)
	}
	m.key("right")
	if m.SelectedCollection != CollectionGrandRivieraHotel {
		t.Fatalf("right wrap -> %q, want grand-riviera-hotel", m.SelectedCollection)
	}
	m.key("left")
	if m.SelectedCollection != CollectionStarlightLodge {
		t.Fatalf("left -> %q, want starlight-lodge", m.SelectedCollection)
	}
}

func TestCollectionEnterBehavior(t *testing.T) {
	m := collectionModel()
	m.key("enter")
	if m.Screen != "select" || m.SelectedCollection != CollectionGrandRivieraHotel {
		t.Fatalf("Enter on Grand Riviera: screen=%q collection=%q", m.Screen, m.SelectedCollection)
	}

	{
		m := collectionModel()
		m.SelectedCollection = CollectionAzurePalmsResort
		m.key("enter")
		if m.Screen != "select" || m.SelectedCollection != CollectionAzurePalmsResort {
			t.Fatalf("Enter on Azure Palms: screen=%q collection=%q, want select", m.Screen, m.SelectedCollection)
		}
	}
	{
		m := collectionModel()
		m.SelectedCollection = CollectionStarlightLodge
		m.key("enter")
		if m.Screen != "select" || m.SelectedCollection != CollectionStarlightLodge {
			t.Fatalf("Enter on Starlight Lodge: screen=%q collection=%q, want select", m.Screen, m.SelectedCollection)
		}
	}
}

func TestCollectionArtworkSelection(t *testing.T) {
	cols := Collections()
	if got := cols[0].Art; got != "grand-riviera-hotel-collection" {
		t.Fatalf("Grand Riviera artwork = %q", got)
	}
	if got := cols[1].Art; got != "azure-palms-resort-collection-available" {
		t.Fatalf("Azure Palms (available) artwork = %q, want available", got)
	}
	if got := cols[2].Art; got != "starlight-lodge-collection-available" {
		t.Fatalf("Starlight Lodge (available) artwork = %q, want available", got)
	}
}

func TestReturningFromOpponentsRestoresCollection(t *testing.T) {
	m := collectionModel()
	m.key("enter")
	if m.Screen != "select" {
		t.Fatalf("Enter did not open opponents: %q", m.Screen)
	}
	m.key("esc")
	if m.Screen != "collection" || m.SelectedCollection != CollectionGrandRivieraHotel {
		t.Fatalf("Esc from opponents: screen=%q collection=%q, want collection/grand-riviera-hotel", m.Screen, m.SelectedCollection)
	}
}

func TestCollectionPlaqueTitle(t *testing.T) {
	want := map[CollectionID][2]string{
		CollectionGrandRivieraHotel: {"Grand Riviera Hotel", "Collection"},
		CollectionAzurePalmsResort:  {"The Azure Palms Resort", "Collection"},
		CollectionStarlightLodge:    {"The Starlight Lodge", "Collection"},
	}
	for _, col := range Collections() {
		title, subtitle := col.PlaqueTitle()
		if title != want[col.ID][0] || subtitle != want[col.ID][1] {
			t.Fatalf("%s plaque = %q / %q, want %q / %q", col.ID, title, subtitle, want[col.ID][0], want[col.ID][1])
		}
	}
}

func TestCollectionScreenFits100x35(t *testing.T) {
	for _, tc := range []struct {
		collection CollectionID
		wantTitle  string
		wantStatus string // "COMING SOON" for unreleased, empty otherwise
	}{
		{CollectionGrandRivieraHotel, "Grand Riviera Hotel", ""},
		{CollectionAzurePalmsResort, "The Azure Palms Resort", ""},
		{CollectionStarlightLodge, "The Starlight Lodge", ""},
	} {
		m := collectionModel()
		m.SelectedCollection = tc.collection
		view := m.View().Content
		lines := strings.Split(view, "\n")
		if len(lines) != 35 {
			t.Fatalf("%s: rendered %d rows, want 35", tc.collection, len(lines))
		}
		for r, line := range lines {
			if w := ansi.StringWidth(line); w > 100 {
				t.Fatalf("%s: row %d width %d > 100 (would wrap)", tc.collection, r, w)
			}
		}
		plain := ansi.Strip(view)
		for _, want := range []string{tc.wantTitle, "Collection"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("%s: missing %q in render", tc.collection, want)
			}
		}
		if tc.wantStatus != "" {
			if !strings.Contains(plain, tc.wantStatus) {
				t.Fatalf("%s: missing %q in render", tc.collection, tc.wantStatus)
			}
		} else if strings.Contains(plain, "COMING SOON") {
			t.Fatalf("%s: available collection shows COMING SOON", tc.collection)
		}
		if !strings.Contains(plain, "/ 3") {
			t.Fatalf("%s: missing navigation pager", tc.collection)
		}
	}
}

func TestCollectionPlaqueOverlaysArtwork(t *testing.T) {
	m := collectionModel()
	lines := strings.Split(m.View().Content, "\n")
	// The artwork spans rows 3..32. The nameplate must sit inside that span
	// (over the image), not on the old title row (row 2).
	titleRow, subtitleRow := -1, -1
	for r, line := range lines {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "Grand Riviera Hotel") {
			titleRow = r
		}
		if strings.Contains(plain, "Collection") {
			subtitleRow = r
		}
	}
	if titleRow < 3 || titleRow > 32 {
		t.Fatalf("plaque title row %d not over artwork rows 3..32", titleRow)
	}
	if subtitleRow != titleRow+1 {
		t.Fatalf("plaque subtitle row %d, want immediately below title row %d", subtitleRow, titleRow)
	}
}

func TestCollectionAccent(t *testing.T) {
	if got := collectionAccent(CollectionGrandRivieraHotel); got != defaultAccent {
		t.Fatalf("grand-riviera accent = %q, want %q", got, defaultAccent)
	}
	if got := collectionAccent(CollectionAzurePalmsResort); got != "#7CD8E8" {
		t.Fatalf("azure accent = %q", got)
	}
	if got := collectionAccent(CollectionStarlightLodge); got != "#90DFA0" {
		t.Fatalf("starlight accent = %q", got)
	}
	if got := collectionAccent(""); got != defaultAccent {
		t.Fatalf("unknown collection accent = %q, want fallback %q", got, defaultAccent)
	}
}

func TestCollectionAccentAppliedAndRestored(t *testing.T) {
	m := collectionModel()
	m.SelectedCollection = CollectionAzurePalmsResort
	if got := m.theme().Accent; got != collectionAccent(CollectionAzurePalmsResort) {
		t.Fatalf("collection screen accent = %q", got)
	}
	m.goScreen("select")
	if got := m.theme().Accent; got != collectionAccent(CollectionAzurePalmsResort) {
		t.Fatalf("select screen accent = %q", got)
	}
	m.goScreen("game")
	if got := m.theme().Accent; got != collectionAccent(CollectionAzurePalmsResort) {
		t.Fatalf("game screen accent = %q", got)
	}
	m.goScreen("settings")
	if got := m.theme().Accent; got != defaultAccent {
		t.Fatalf("settings screen accent = %q, want default %q", got, defaultAccent)
	}
	m.goScreen("opening")
	if got := m.theme().Accent; got != defaultAccent {
		t.Fatalf("opening screen accent = %q, want default %q", got, defaultAccent)
	}
}

func TestCollectionDoubleClickOpens(t *testing.T) {
	m := collectionModel()
	now := time.Now()
	m.clickHit("collection-art", now)
	if m.Screen != "collection" {
		t.Fatalf("single click opened collection: screen=%q", m.Screen)
	}
	m.clickHit("collection-art", now.Add(100*time.Millisecond))
	if m.Screen != "select" {
		t.Fatalf("double click did not open collection: screen=%q", m.Screen)
	}
}

func TestCollectionDoubleClickOpensStarlight(t *testing.T) {
	m := collectionModel()
	m.SelectedCollection = CollectionStarlightLodge
	now := time.Now()
	m.clickHit("collection-art", now)
	m.clickHit("collection-art", now.Add(100*time.Millisecond))
	if m.Screen != "select" {
		t.Fatalf("Starlight double click did not open collection: screen=%q", m.Screen)
	}
}

func TestCollectionDoubleClickNavArrowsDoNotOpen(t *testing.T) {
	m := collectionModel()
	now := time.Now()
	m.clickHit("collection-prev", now)
	m.clickHit("collection-prev", now.Add(100*time.Millisecond))
	if m.Screen != "collection" {
		t.Fatalf("double-clicking nav arrows opened collection: screen=%q", m.Screen)
	}
}

func TestCollectionArtHitRegistered(t *testing.T) {
	for _, sz := range [][2]int{{100, 35}, {104, 40}} {
		m := collectionModel()
		m.resize(sz[0], sz[1])
		canvas := m.render()
		var artHit *Hit
		for i := range canvas.Hits {
			if canvas.Hits[i].ID == "collection-art" {
				artHit = &canvas.Hits[i]
			}
		}
		if artHit == nil {
			t.Fatalf("%dx%d: no collection-art hit", sz[0], sz[1])
		}
		if artHit.W != collectionColumns || artHit.H != collectionRows {
			t.Fatalf("%dx%d: hit %dx%d, want %dx%d", sz[0], sz[1], artHit.W, artHit.H, collectionColumns, collectionRows)
		}
		if !artHit.contains(artHit.X+artHit.W/2, artHit.Y+artHit.H/2) {
			t.Fatalf("%dx%d: plaque centre not covered by artwork hit", sz[0], sz[1])
		}
		if left, right := artHit.X, m.W-artHit.X-artHit.W; left != right {
			t.Fatalf("%dx%d: artwork hit not centred (left=%d right=%d)", sz[0], sz[1], left, right)
		}
	}
}

func TestCollectionScreenShowsOpenActionOnlyWhenAvailable(t *testing.T) {
	m := collectionModel()
	m.SelectedCollection = CollectionGrandRivieraHotel
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "Enter: Open") {
		t.Fatal("available collection is missing the Enter: Open action")
	}
	m.SelectedCollection = CollectionStarlightLodge
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "Enter: Open") {
		t.Fatal("available Starlight collection is missing the Enter: Open action")
	}
}
