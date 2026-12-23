# Midnight Royale — pacing and opponent intelligence

This document is the design record for the pacing and opponent-intelligence
tuning pass. It supersedes the historical 1,000-chip starting stack and the
manual per-attempt difficulty selector. Authoritative gameplay/progression
rules remain in `docs/GAMEPLAY-RULES.md`.

## 1. Rule change: 500-chip starting stacks

- **500 chips per player at the start of every playable level** (ante 25, 50-chip
  amount step, minimum opening bet 50). This supersedes the previous 1,000-chip
  starting-stack requirement.
- The stack is a single shared rules/configuration value in
  `game.DefaultConfig()` (`StartingStack: 500`); it is not duplicated in UI or
  engine code.
- Every path that starts or resets a level — new game, level advance, level
  regression, level-1 retry, and Play again — resets both stacks to 500.
- Historical reports and recordings may still show 1,000; `docs/GAMEPLAY-RULES.md`
  marks 500 as the current rule and 1,000 as superseded.

**Why 500:** the previous 1,000-chip levels took ~44-48 hands to resolve
against even a passive opponent, which is the primary cause of the
"half-hour against Amy" experience. Halving the stack roughly halves-to-thirds
the hands per level (measured below) while keeping the no-limit betting,
0-5 draw, and level-lifecycle rules untouched.

## 2. Character order and difficulty

Fixed order (recommended difficulty order, not an unlock prerequisite):

1. Amy · 2. Chloe · 3. Ruby · 4. Jenny · 5. Sophie · 6. Vanessa ·
7. Candy · 8. Roxanne · 9. Tiffany · 10. Scarlett · 11. Victoria · 12. Electra

Player-facing bands (informational, never user-selectable):

| Positions | Band |
|---|---|
| 01-04 | Easy |
| 05-08 | Medium |
| 09-12 | Challenging |

Each character has a **fixed** profile (stable through an attempt). Selecting a
character never changes their band, and no earlier character must be defeated or
purchased to play a character you already own.

## 3. AI observation boundary

An opponent may use only:

- its own five cards,
- the public pot and both stacks,
- the public betting history within the current hand,
- public exchange counts, only after those exchanges have occurred,
- the current game phase and legal actions,
- its own independent strategy randomness.

It never receives or inspects: the player's hidden cards, hidden discards, the
remaining deck order, future cards, the deck's random seed/state, or any engine
internals that would indirectly expose those values. `opponent.DecisionView` is
the enforced boundary: it carries no field for hidden cards, discards, deck, or
seed (verified structurally and behaviorally by tests).

Strategy randomness is separate from deck randomness. A bot profile (and the
number of AI random draws) never changes the cards dealt for an otherwise
identical deck fixture and action path. Changing a profile or its randomness
source leaves the deal unchanged.

## 4. Strategy separation

The strategy is deliberately small and explicit, with a clean separation of:

1. **Hand evaluation** — reused from `game.InternalEvaluator` (not replaced).
2. **Exchange strategy** — `ChooseDraw`.
3. **Value betting** — `ChooseBet` + `valueBetSize`.
4. **Bluff decisions** — `rollsBluff` / `canRaiseBluff`.
5. **Personality parameters** — per-character `Aggression`, `Calling`, `Bluffing`.
6. **Skill/error parameters** — the `Difficulty` tier (Beginner/Casual/Competent/
   Confident) plus small bounded mistake/jitter rates.

Personality is independent of skill: e.g. Victoria is calm (low aggression) but
strong (Confident), while Vanessa is aggressive but medium skill.

## 5. Draw strategy and bounded mistakes

- Premium made hands (straight or better) are never broken.
- Duplicate ranks (pairs, trips, two pair) are retained.
- Four-flush / four-straight draws: chased only by higher tiers (Casual chases a
  four-flush; Competent/Confident chase both; Beginner chases neither).
- High-card hands keep the two highest cards, with a bounded mistake for early
  tiers: Beginner drops the second-best high card 12% of the time, Casual 6%.

The mistakes are intentionally limited to genuinely uncertain high-card hands
and never produce an absurd discard.

## 6. Betting and bluffing

**Early (Amy-Jenny).** Rare bluffs (bluff multiplier 0.5-0.8); understandable,
simple sizing; miss value bets (Beginner 20%, Casual 8%); bounded sizing jitter
(±1 step, 30%/15%); call pairs too much and pay off stronger hands; fold weak
hands under real pressure.

**Middle (Sophie-Roxanne).** More selective calls (price-aware); no missed value
bets; occasional bluffs (multiplier 0.8-1.1); use the public exchange-count
signal; fewer obvious mistakes.

**Later (Tiffany-Electra).** Price-aware calls that are not intimidated by raw
size; selective, occasional bold bluffs (multiplier 1.1-1.3, plus a bounded
raise-bluff in small pots); better value sizing; still fold and make mistakes.
Victoria and Electra are the strongest intended opponents.

"Harder" does not mean constantly bluffing, constantly calling, or constantly
moving all-in. Bluff rates are bounded and rise monotonically but gently
(measured ~4% of aggressive actions for Amy up to ~17% for Electra).

### Public exchange count as a weak signal

A later opponent (Competent/Confident), in the second betting round, treats a
player draw of 4+ cards as a weak contextual signal: it slightly widens the
marginal call (treats the pot as 6/5 its size). This is bounded and never
overrides the bot's own hand or the price. Four exchanged cards do not prove a
weak final hand — the player may have improved dramatically. Early opponents
largely ignore this nuance. The signal is gated to the post-draw phase, so it
never affects a pre-draw decision.

## 7. Parameter meanings

`opponent.Profile`:

- `Difficulty` (skill tier): Beginner / Casual / Competent / Confident — drives
  call/fold discipline, draw quality, bluff multiplier, missed-value and
  sizing-mistake rates.
- `Band`: Easy / Medium / Challenging — the player-facing label.
- `Personality.Aggression`: raise/aggressive lean (percentage).
- `Personality.Calling`: loose-call lean (percentage).
- `Personality.Bluffing`: base bluff lean (percentage), scaled by a per-tier
  multiplier.

`game.Config`: `StartingStack` (500), `Ante` (25), `MinBet` (50), `BetStep` (50),
`StartingDealer`.

## 8. Simulation and measurement

See `docs/SIMULATION.md` for the commands, reference policies, and the full
before/after tables.

Primary seed `20260908`; use a held-out validation seed (e.g. `777001`) when
re-tuning to reduce overfitting. Capped attempts are reported explicitly.

## 9. Pacing estimate (playtesting target, not certified)

Amy's intended full four-level attempt is ~5-10 minutes. Simulation shows ~6-16
hands per level for realistic policies at 500 chips, i.e. ~24-64 hands for a
full run. With a stated ~12-20 s/hand human decision time (fixed overhead: 200 ms
per card reveal, plus two betting decisions and one draw decision per hand),
that is roughly 6-16 minutes depending on play style — a large improvement over
the prior ~44-48 hands/level. This is an estimate, not a certification: only
human playtesting can confirm the 5-10 minute target.

## 10. Known limitations

- Bot-vs-policy simulation is not human difficulty; no minute-per-hand claim is
  made without a stated assumption.
- The `tight` reference policy is intentionally degenerate and cannot complete a
  full attempt against the strongest characters within the hand budget.
- A held-out validation seed set was not exhaustively re-run; the tuning was
  developed against the primary seed.
- No LLM-based opponents, no long-term player modeling (out of scope by design).
