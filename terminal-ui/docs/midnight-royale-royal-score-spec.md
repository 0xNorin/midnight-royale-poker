# Midnight Royale — Royal Score and collection high scores

**Status:** Implemented in 1.2.1 (local, single-machine). The rules below are the finalized decisions; they supersede the earlier draft where the two differ. 2026-09-25
**Purpose:** Document the scoring rules, persistence behavior, and UI intent for the local high score feature.

## 1. Player experience

- Each character has four playable poker stages (images 1–4). Image 5 is the clear reward and does not add a scoring stage.
- A character run begins at image 1 and ends when image 5 is reached or the player leaves the run.
- Clearing a character awards a **Royal Score from 0 to 10,000**. The score begins at 10,000 and falls when the player loses hands or stages.
- The game keeps the **best score for each character**. A later, weaker clear never reduces that record.
- A collection total is the sum of its characters' recorded best scores. It is shown as an ongoing sum with a registered-results count (for example `8/12`) and is called a complete high score only when **every** character in the collection has a real recorded score. Read the character count from collection content, never hardcode it.
- A character cleared before 1.2.1 keeps its `COMPLETED` status but has no `BEST` until it is cleared again with a recorded score. Migration never invents historical scores.
- A future online leaderboard may use the collection total. Uploading scores is **outside the scope** of the local implementation.

## 2. Scoring rules

For **one character run**, covering the journey from stage 1 through clearing all four playable stages:

```text
starting score   = 10,000
lost hand        = −250
lost stage       = −1,000 in addition to any lost-hand deduction
final score      = max(0, 10,000 − 250 × lost_hands
                               − 1,000 × lost_stages)
```

A **lost hand** is a hand ending in the player folding or losing at showdown. A tie (split pot) costs nothing. Count each settled hand exactly once, not once per betting round. When the hand also knocks the player out of a stage, apply **both** the lost-hand deduction (−250) and the lost-stage deduction (−1,000), including a knockout that restarts stage 1. At later stages the existing fallback rule applies; deductions already earned in the current run carry over to the fallback level or the level-1 retry.

A new run starts with fresh counters; an abandoned run produces no result.

Award a score **only after the character is cleared**. An incomplete or abandoned run cannot create a new best score. Zero is the score floor, so `0` is a valid score for a cleared character. Store **cleared status separately** from score; never use `score > 0` as the definition of a clear.

This is a **dominance score**, not a timer. Extra hands and the final chip stack have no direct scoring effect. A fold has the same hand deduction as a showdown loss. Winning hands, pot size, hand rank, bluffs, elapsed time, and number of discarded cards do not add points.

### Character score examples

| Lost hands | Lost stages | Calculation | Royal Score |
|---:|---:|---|---:|
| 0 | 0 | 10,000 | **10,000** |
| 1 | 0 | 10,000 − 250 | **9,750** |
| 3 | 0 | 10,000 − 750 | **9,250** |
| 4 | 0 | 10,000 − 1,000 | **9,000** |
| 8 | 0 | 10,000 − 2,000 | **8,000** |
| 5 | 1 | 10,000 − 1,250 − 1,000 | **7,750** |
| 20 | 1 | 10,000 − 5,000 − 1,000 | **4,000** |

**10,000** means clearing the character without losing a single hand or stage: a perfect score. There is no separate `Clean Run +1,000` bonus.

## 3. Best scores and collection totals

1. Record completed runs and keep the highest valid result per character. A replay may raise but never lower that character's best score.
2. **Collection total = the sum of the recorded best score for every character in that collection.** The scores may come from different runs; this is **not** a single uninterrupted run through the entire collection.
3. Show the total as an ongoing sum with the number of registered results (for example `8/12`). Only once **every** character has a real recorded score is the total presented as the complete high score.
4. Improving a character's record immediately increases the completed collection total by the difference.
5. Key records by stable collection and character IDs, so renames or display-order changes cannot attach scores to the wrong character. Preserve existing ownership and progress behavior.
6. Store a scoring-rule version (`score_version`) with results. A save that predates Royal Score entirely (no `score_version` and no `best_score` anywhere) must load with `COMPLETED` intact but no `BEST` — never invent a historical score.
7. The save schema is version **5** (`version: 5`). Version 4 (the 1.2.0 schema, `PreScoreVersion`) is migrated to version 5 in place on load. A version-4 file carrying `score_version: 1` alongside `best_score` (scored development data written before 1.2.1) migrates with its scores preserved; a plain version-4 file has no scores and none are invented.
8. **Score-version mismatch is fail-safe, not lossy.** A save whose `score_version` is any value other than `1` (a scoring rule this build does not implement), or that carries `best_score` values with no `score_version` at all, fails the load: no scores are mixed, dropped, or erased, and the store refuses to overwrite the original bytes (a later save is blocked). The original file stays intact for a future build that understands the other rule.

## 4. Presentation in the terminal game

Keep scores secondary to the character art and poker gameplay.

- **Character info pages** show the character's `BEST` discreetly (for example `BEST 8,750`). The spot stays empty when no score is recorded.
- **Image 5** shows a small plaque with the **current run's** score, using the existing victory music and dialog.
- **Victory dialog** clearly shows `THIS RUN`, `CHARACTER BEST`, and `COLLECTION TOTAL` (with the registered-results count), plus a smaller explanation line for the lost-hand and lost-stage deductions. A new personal best is highlighted. When the final required result is recorded, the dialog adds a short collection-complete congratulations and makes the total more prominent. The dialog keeps three choices: `Close window`, `Play again`, and `Character selection` (the latter returns to character selection in the same collection).
- **Character selection** shows `HIGH SCORE: XX` centered above the collection nameplate; the collection selection screen shows the same completed record discreetly. Neither complete-record line appears until every character has a recorded score.
- Layouts remain usable at the project's smaller terminal sizes and in ASCII mode.

## 5. Future online high scores (out of scope)

A future leaderboard can have **one list per collection**, comparing completed collection totals. Design submission and verification separately; a local save file is not automatically trustworthy evidence for a public leaderboard. Decide how results, content version, and scoring-rule version are validated before accepting uploads.

## 6. Implementation checks

- Count a lost hand exactly once at fold or showdown; a tie has no deduction.
- When one hand knocks out the player, apply `−250` and `−1,000`, including at stage 1.
- Keep deductions throughout the same character run, including stage fallback and the level-1 retry. Reset them only when a genuinely new run starts.
- Never allow a negative score or save a new best score for an abandoned run.
- Keep clear status separate from score: `0` may be a completed result, and a cleared-but-unscored character shows `COMPLETED` without `BEST`.
- Only improve existing best scores, and recalculate a completed collection total from its saved character bests.
- Verify the real collection roster when calculating the maximum: `10,000 × character count`; `120,000` applies to 12 characters.
- Keep future online submission separate from local scoring until its verification model is designed.
