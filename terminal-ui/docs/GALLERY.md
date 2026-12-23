# Earned artwork Gallery & Royal Score

## Current verified functionality

Midnight Royale ships **3 collections**, **36 characters**, and **180 scenes**
(`grand-riviera-hotel`, `azure-palms-resort`, and `starlight-lodge` — 12
opponents each). Each collection keeps its own isolated Gallery and score
namespace keyed by stable collection ID and character ID (never display labels
or list indices).

- **Image 1** is always the starting portrait and is never a Gallery reward.
- **Images 2, 3, and 4** are earned when a settled real match proves the
  corresponding level advance. On desktop they save before the level-result
  dialog requires another input; over SSH with optional player profiles they
  commit immediately at the settled hand result before Continue.
- **Image 5 (Victory)** atomically grants images 2–5, marks `Completed`, and
  records the run's **Royal Score** (starting at 10,000, minus 250 per lost
  hand and 1,000 per lost stage, floored at 0; recorded `0` is a genuine
  result). Losses, level retreats, retries, replays, restarts, and character
  selection can never revoke earned artwork or lower a personal best.
- **Gallery screen:** always reachable from Character Selection. An empty
  Gallery shows the empty state and **Back to Characters**. A populated
  overview lists only characters with earned images, displays earned counts out
  of 4, and leaves unearned positions unpreviewed (`NOT YET`). Detail view
  reuses the 96-column portrait renderer with independent cursor and scroll.
- **Completed badge:** proven completed characters carry a gold upper-right
  `COMPLETED` label on their character tile without shifting the 28×14 face.
- **Collection High Score:** displayed once every character in that collection
  has a recorded Royal Score (sum of character bests over the current roster).

## Local desktop persistence (schema v5, Royal Score v1)

Desktop saves live locally in the OS user config directory (`save.json`, schema
version `5`, `score_version: 1`) and store collection → character →
`earned_images`, `completed`, and `best_score`, plus local display/audio
preferences.

- Legacy v1–v4 saves migrate automatically in place after writing a sibling
  versioned backup (`.v<N>.bak`) without overwriting existing backups.
- Unknown collection or character IDs survive load/save for forward
  compatibility while being excluded from current collection totals.
- Unsupported future save or score versions fail closed without overwriting the
  original file.
- Production saves stay isolated from implicit `--dev` / `--fixture-demo`
  development paths (`MidnightRoyale-Development`). Explicit `--save-path`
  remains authoritative for QA.
- Developer shortcuts (`F12`, `F3`–`F9`) are restricted to explicit `--dev`
  mode, disabled completely in hosted SSH play, and never emit durable online
  milestones or production gallery unlocks.

## Optional SSH Player Profiles (Save Code)

When an SSH server enables `MR_PROFILE_DB` (off by default), players still
start as **Guest** in memory with zero mandatory prompts, and can optionally
create or enter a private 28-character **Save Code** from the centered
`[ P Profile ]` header button on Collection or Character Selection:

- Restores earned Gallery images (including partial paths 2–4), completed
  characters, personal bests, collection totals, optional nickname, and last
  collection/character with a saved milestone.
- New runs always start at image 1; mid-hand cards, chip stacks, and active
  stages do not resume across disconnects.
- Display settings, audio pairing, sound effects, and the 18+ confirmation
  always remain per-connection.

## Automated coverage

- `internal/progress/` (`progress_test.go`, `gallery_test.go`, `score_test.go`, `fault_test.go`)
- `internal/ui/` (`gallery*_test.go`, `completed_marker_test.go`, `royal_score_test.go`, `run_integrity_test.go`, `profile_ui_test.go`)
- `internal/profile/` and `internal/profile/sqlite/` (`profile_test.go`, `store_test.go`)
- `internal/sshserver/` (`profile_session_test.go`, `profile_ui_e2e_test.go`, `profile_load_test.go`)
