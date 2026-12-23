# Midnight Royale — simulation and pacing

Deterministic, headless pacing studies. A "study" plays every character against
a small set of fixed reference player policies — **not** claims about how real
people play — and reports per-hand and per-attempt metrics. Single-level results
(play until a bust) and full multi-level attempts (with regression and free
level-1 retries) are reported separately.

## Reference policies

The bot is `opponent.Bot` (fixed per character; see `docs/PACING-AND-AI.md`).
The four reference player policies exercise different player styles:

- **tight** — conservative: folds weak hands, never bluffs.
- **value** — straightforward: bets pairs+, calls fair prices.
- **loose** — loose/passive: calls too much, rarely bets.
- **aggressive** — bets/raises often, bluffs with bounded frequency.

The older single-passive baseline (`baselineBet`/`baselineDraw`, used by
`cmd/simulate -matches`) remains for before/after comparisons: check when possible, open at
the minimum bet with two pair or better, call with a pair or better or when the
price is at most one fifth of the pot, never raise, and keep the two highest
cards unless holding a made hand or duplicate ranks.

A bot **bluff** is defined as a Bet or Raise with a high-card hand (no pair or
better). This is the same definition used by the strategy tests and the study.

## Commands

```bash
# Single-passive-baseline comparison (4 difficulty bands, one passive policy):
go run ./cmd/simulate -matches 300 -seed 20260908 -max-hands 300

# Full 12-character x 4-policy study (single-level + full attempts):
go run ./cmd/simulate -study-levels 200 -study-attempts 100 -seed 20260908

# Same study at an explicit stack size (isolates the 1000 -> 500 effect):
go run ./cmd/simulate -study-levels 200 -study-attempts 100 -seed 20260908 -study-stack 1000
```

Capped (unfinished) attempts are counted and reported, never silently treated
as completions. A single-level match caps at 150 hands; a full attempt caps at
400 hands. Seeds are fixed and documented for reproducibility; a separate
validation seed set should be used when re-tuning (see below).

## Before / after (500-chip rule change + new profiles)

Same passive `baselineBet` policy, 300 matches per band, seed `20260908`:

| Band (representative) | Stack | Hands/level | Bot level-win rate |
|---|---|---|---|
| Beginner (Amy)        | 1,000 (before) | 47.6 | 0.92 |
| Casual (Jenny)        | 1,000 (before) | 44.8 | 0.94 |
| Competent (Candy)     | 1,000 (before) | 43.7 | 0.94 |
| Confident (Scarlett)  | 1,000 (before) | 43.8 | 0.94 |
| Beginner (Amy)        | 500 (after)    | 16.5 | 0.54 |
| Casual (Jenny)        | 500 (after)    | 14.6 | 0.58 |
| Competent (Candy)     | 500 (after)    | 14.2 | 0.60 |
| Confident (Scarlett)  | 500 (after)    | 13.7 | 0.60 |

The stack change is the dominant pacing lever: with otherwise-identical new
profiles, Amy drops from 41.0 hands/level at 1,000 chips to 15.2 at 500 (Electra
46.3 -> 18.9) against the `value` policy. The profile changes then re-balance
the win rate from ~92-94% (bot dominates a passive player) to ~54-60% (a passive
player now wins ~40-46% of levels).

## 12 characters x 4 policies (500 chips, new profiles)

Representative rows
(mean hands per completed level, bot level-win rate, bluff rate = bluffs /
aggressive actions):

| Character | Band | tight | value | loose | aggressive | bluff rate |
|---|---|---|---|---|---|---|
| Amy       | Easy       | 55.8 / 0.34 | 15.2 / 0.34 | 8.7 / 0.77 | 7.9 / 0.57 | ~0.04 |
| Jenny     | Easy       | 53.5 / 0.45 | 13.8 / 0.39 | 7.1 / 0.81 | 6.8 / 0.57 | ~0.05 |
| Sophie    | Medium     | 54.3 / 0.49 | 16.5 / 0.36 | 7.5 / 0.77 | 8.3 / 0.51 | ~0.06 |
| Candy     | Medium     | 51.5 / 0.89 | 18.8 / 0.60 | 7.0 / 0.80 | 8.2 / 0.58 | ~0.10 |
| Tiffany   | Challenging| 52.9 / 0.90 | 20.6 / 0.53 | 6.3 / 0.73 | 9.0 / 0.56 | ~0.11 |
| Victoria  | Challenging| 53.2 / 0.88 | 18.9 / 0.51 | 6.9 / 0.76 | 9.4 / 0.58 | ~0.13 |
| Electra   | Challenging| 47.2 / 0.95 | 18.9 / 0.56 | 6.5 / 0.71 | 9.1 / 0.54 | ~0.17 |

Notes:

- The **tight** reference policy demonstrates the "endless tiny pots"
  anti-pattern from the player side: ~50 hands/level and, against the strongest
  characters, it cannot complete a full attempt within the 400-hand budget
  (reported as capped). It is a degenerate reference, not a recommendation.
- **loose** pays off the bot (bot wins ~71-86%) and busts fast (~6-9 hands).
- **value** and **aggressive** are the realistic middle: ~7-20 hands/level and a
  near-even win rate against early characters, tightening against later ones.
- Bluff rate rises monotonically with intended challenge (~4% Amy -> ~17%
  Electra) and stays bounded; no profile bluffs constantly.

## Interpretation and limitations

- These are bot-vs-policy numbers, not human difficulty. A minute-per-hand
  estimate is only meaningful with a stated per-hand decision-time assumption
  (see `docs/PACING-AND-AI.md`).
- Chip conservation holds exactly across every studied level (zero failures).
- The reference policies are deliberately simple and are not a claim about how
  any real player behaves; several are intentionally degenerate to expose
  anti-patterns.
- Re-tune against the primary seed `20260908`, then confirm on a held-out
  validation seed set (e.g. `777001`) to reduce overfitting.
