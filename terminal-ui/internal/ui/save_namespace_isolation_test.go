package ui

import (
	"testing"

	"midnight-royale/internal/progress"
)

// TestProgressNamespaceIsolation pins the save/gallery namespace per
// collection. Grand Riviera keeps its historical namespace (byte-identical to
// the progress package constant) so existing saves never orphan, while Azure
// Palms and Starlight Lodge each get their own distinct namespace.
func TestProgressNamespaceIsolation(t *testing.T) {
	if got := progressNamespace(CollectionGrandRivieraHotel); got != progress.GrandRivieraHotel {
		t.Fatalf("grand-riviera namespace = %q, want %q", got, progress.GrandRivieraHotel)
	}
	if got := progressNamespace(CollectionAzurePalmsResort); got != "azure-palms-resort" {
		t.Fatalf("azure-palms namespace = %q", got)
	}
	if got := progressNamespace(CollectionStarlightLodge); got != "starlight-lodge" {
		t.Fatalf("starlight-lodge namespace = %q", got)
	}
}

// TestGrandRivieraSaveNamespaceUnchanged guards the migration invariant: the
// legacy Grand Riviera collection ID must stay byte-identical to the progress
// package's GrandRivieraHotel constant so existing save files keep resolving.
func TestGrandRivieraSaveNamespaceUnchanged(t *testing.T) {
	if CollectionGrandRivieraHotel != CollectionID(progress.GrandRivieraHotel) {
		t.Fatalf("CollectionGrandRivieraHotel = %q, progress.GrandRivieraHotel = %q",
			CollectionGrandRivieraHotel, progress.GrandRivieraHotel)
	}
}

// TestStarlightArtworkEarnsIntoItsOwnNamespace verifies earned Starlight Lodge
// artwork lands under the "starlight-lodge" namespace and never bleeds into the
// Grand Riviera or Azure Palms namespaces.
func TestStarlightArtworkEarnsIntoItsOwnNamespace(t *testing.T) {
	m := fixture()
	m.Save = progress.NewData()

	if !m.Save.Earn(progressNamespace(CollectionStarlightLodge), "sora", 2) {
		t.Fatal("Earn(starlight-lodge, sora, 2) reported no change")
	}

	if cp := m.Save.Character("starlight-lodge", "sora"); len(cp.EarnedImages) != 1 || cp.EarnedImages[0] != 2 {
		t.Fatalf("starlight-lodge sora earned = %v, want [2]", cp.EarnedImages)
	}
	if cp := m.Save.Character(progressNamespace(CollectionGrandRivieraHotel), "sora"); len(cp.EarnedImages) != 0 {
		t.Fatalf("grand-riviera-hotel sora earned = %v, want empty", cp.EarnedImages)
	}
	if cp := m.Save.Character(progressNamespace(CollectionAzurePalmsResort), "sora"); len(cp.EarnedImages) != 0 {
		t.Fatalf("azure-palms-resort sora earned = %v, want empty", cp.EarnedImages)
	}
}
