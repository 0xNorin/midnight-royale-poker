# Collections

The collection selector sits between the 18+ gate and the opponent selector.
This document describes the single source of truth and how to extend it.

## Catalog

`internal/ui/collections.go` holds the typed catalog:

- `CollectionID` — stable machine identifier (never a display name or index).
- `ReleaseState` — `ReleaseAvailable` or `ReleaseComingSoon`.
- `Collection` — ID, display name, release state, and artwork asset keys.
- `Collections()` — the catalog in display order.

The three stable IDs, in order, are:

| ID | Display name | State |
|---|---|---|
| `grand-riviera-hotel` | Grand Riviera Hotel Collection | Available |
| `azure-palms-resort` | The Azure Palms Resort Collection | Available |
| `starlight-lodge` | The Starlight Lodge Collection | Available |

`DefaultCollectionID` (`grand-riviera-hotel`) is the single backward-compatible
default for deep links (`--screen select`) and internal entry points.

Saves refer to these IDs, so **never change them after release.**

## Opponent membership

Membership lives on the opponent definition: `Character.Collection`
(`internal/ui/fixtures.go`). There is no second membership registry. The
opponent selector renders `Model.roster()`, which filters `m.Characters` by
`m.SelectedCollection`.

Opponents span all three collections (12 each). Membership lives on each
`Character` entry via `Character.Collection`.

## Adding a collection

1. Add a `CollectionID` constant and a `Collection` entry to `Collections()`
   with its display name, `ReleaseComingSoon`, and its artwork asset keys.
2. Add the framed `.ans` picture (94×30) under
   `../players/terminal-artwork/collections/`, list it in `cmd/packart`, and run
   `make art`.
3. Add opponents by appending them to `Characters()` with the collection's
   `CollectionID`; add their art/faces as usual.

When ready to ship, flip the entry's `State` to `ReleaseAvailable`. Nothing
else is required for the selector to offer it — the artwork switch below is
automatic.

## Release state and artwork

`Collection.ArtworkKey()` selects the asset from state:

- `ReleaseAvailable` → `AvailableArt`
- `ReleaseComingSoon` → `DisabledArt` (falls back to `AvailableArt` if empty)

Grand Riviera has only its active artwork (`DisabledArt` empty); Azure Palms and
Starlight Lodge have both, so the artwork switches on release state with no code
change.

## Everything is included

`ReleaseComingSoon` only means that a collection is not finished. There are no
prices, locks or purchases, and none should be added.

## Screen flow

`opening → (18+ gate) → collection → select → intro → game`. The collection
screen shows one framed artwork at a time (94×30 centred in the 100-column
viewport), `←`/`→` navigate (wrapping), Enter opens an available collection,
Esc returns to the title screen. Coming-soon collections show `COMING SOON` and
ignore Enter.
