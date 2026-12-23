package profile

import (
	"slices"

	"midnight-royale/internal/progress"
)

// CollectionSpec describes one immutable collection and its ordered character
// roster.
type CollectionSpec struct {
	ID           string
	Name         string
	CharacterIDs []string
}

// Catalog is an immutable snapshot of all collections and their members built
// once from the shipped UI roster at server/app startup.
type Catalog struct {
	collections []CollectionSpec
	byID        map[string]CollectionSpec
	members     map[string]map[string]struct{}
}

// NewCatalog deep-copies collections into an immutable Catalog.
func NewCatalog(collections []CollectionSpec) Catalog {
	c := Catalog{
		collections: make([]CollectionSpec, 0, len(collections)),
		byID:        make(map[string]CollectionSpec, len(collections)),
		members:     make(map[string]map[string]struct{}, len(collections)),
	}
	for _, col := range collections {
		if col.ID == "" {
			continue
		}
		ids := make([]string, 0, len(col.CharacterIDs))
		seen := make(map[string]struct{}, len(col.CharacterIDs))
		for _, id := range col.CharacterIDs {
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
		spec := CollectionSpec{
			ID:           col.ID,
			Name:         col.Name,
			CharacterIDs: ids,
		}
		c.collections = append(c.collections, spec)
		c.byID[spec.ID] = spec
		c.members[spec.ID] = seen
	}
	return c
}

// Collections returns a defensive copy of all collection specs in display order.
func (c Catalog) Collections() []CollectionSpec {
	out := make([]CollectionSpec, len(c.collections))
	for i, col := range c.collections {
		out[i] = CollectionSpec{
			ID:           col.ID,
			Name:         col.Name,
			CharacterIDs: slices.Clone(col.CharacterIDs),
		}
	}
	return out
}

// HasCollection reports whether collectionID exists in the catalog.
func (c Catalog) HasCollection(collectionID string) bool {
	_, ok := c.byID[collectionID]
	return ok
}

// HasMember reports whether characterID belongs to collectionID in the catalog.
func (c Catalog) HasMember(collectionID, characterID string) bool {
	m, ok := c.members[collectionID]
	if !ok {
		return false
	}
	_, exists := m[characterID]
	return exists
}

// Roster returns a copy of the ordered character IDs for collectionID.
func (c Catalog) Roster(collectionID string) []string {
	spec, ok := c.byID[collectionID]
	if !ok {
		return nil
	}
	return slices.Clone(spec.CharacterIDs)
}

// SortedMembers returns the sorted unique character IDs for collectionID. Used
// for roster-version membership comparison so display renames or reorders do not
// bump roster_version.
func (c Catalog) SortedMembers(collectionID string) []string {
	ids := c.Roster(collectionID)
	slices.Sort(ids)
	return ids
}

// TotalGalleryImages returns the dynamic denominator of earnable gallery images
// (4 images 2..5 per catalog character).
func (c Catalog) TotalGalleryImages() int {
	const imagesPerChar = progress.FinalArtworkImage - progress.FirstEarnedArtworkImage + 1
	total := 0
	for _, col := range c.collections {
		total += len(col.CharacterIDs) * imagesPerChar
	}
	return total
}

// CollectionSummary is a pure per-collection view calculated from progress.Data
// and Catalog without mutating UI selection state.
type CollectionSummary struct {
	CollectionID string
	Name         string
	Recorded     int
	Total        int
	Score        int
	Complete     bool
}

// Summary aggregates private progress across every collection plus distinct
// earned gallery images (2..5).
type Summary struct {
	Collections   []CollectionSummary
	GalleryEarned int
	GalleryTotal  int
}

// Summarize computes a complete profile summary directly from data and catalog.
// Counts mean characters with recorded scores (including 0); partial sums are
// private progress; GalleryEarned counts distinct earned images 2..5 across all
// current catalog characters, including partial uncompleted paths.
func Summarize(data progress.Data, catalog Catalog) Summary {
	cols := catalog.Collections()
	out := Summary{
		Collections:  make([]CollectionSummary, 0, len(cols)),
		GalleryTotal: catalog.TotalGalleryImages(),
	}
	for _, col := range cols {
		sum, recorded := data.CollectionScoreFor(col.ID, col.CharacterIDs)
		total := len(col.CharacterIDs)
		out.Collections = append(out.Collections, CollectionSummary{
			CollectionID: col.ID,
			Name:         col.Name,
			Recorded:     recorded,
			Total:        total,
			Score:        sum,
			Complete:     total > 0 && recorded == total,
		})
		for _, charID := range col.CharacterIDs {
			cp := data.Character(col.ID, charID)
			var seen [6]bool
			for _, img := range cp.EarnedImages {
				if img >= progress.FirstEarnedArtworkImage && img <= progress.FinalArtworkImage && !seen[img] {
					seen[img] = true
					out.GalleryEarned++
				}
			}
		}
	}
	return out
}
