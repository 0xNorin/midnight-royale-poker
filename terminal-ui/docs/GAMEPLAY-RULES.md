# Midnight Royale — gameplay rules

This is the single authoritative document for Midnight Royale's gameplay and
progression. Anything here marked **Approved** is a product decision and must
not be changed without the owner's sign-off. Values marked **Tuning default**
are configurable starting values, deliberately kept separate from the approved
rules so they can be adjusted after playtesting.

## 1. Match structure (Approved)

- One player versus one character (heads-up).
- Standard 52-card deck, no jokers.
- Five-card draw: each player receives five private cards.
- Exactly one exchange opportunity per player per hand.
- Each player may exchange **zero to five** cards in that opportunity.
- Exchanging cards costs nothing extra; betting is a separate, earlier/later step.
- Standard poker hand rankings and tie breakers; suits never break ties.
- Fair dealing. Difficulty, personality, dialogue, and animation never change
  which cards are dealt or the probabilities.

## 2. Betting sequence (Approved)

Two betting rounds per hand, mirroring the classic five-card draw cadence:

1. Ante is paid by both players.
2. Five cards are dealt to each player.
3. **First betting round.**
4. **Draw** — one exchange each (zero to five cards).
5. **Second betting round.**
6. Showdown, or fold settlement.

The non-dealer acts first in both betting rounds. Betting must finish before the
draw or showdown proceeds; there are no card exchanges after the second betting
round.

### Betting actions (Approved)

| Action | Meaning |
|---|---|
| Check | Pass when nothing is owed. |
| Call | Match the current bet. |
| Bet | Open the betting when nothing is owed. |
| Raise | Increase an existing bet (the picker shows **raise to**, i.e. the total this round). |
| Fold | Abandon the hand. |
| All-in | Commit the entire remaining stack. |

### No-limit behavior (Approved)

- Integer arithmetic only.
- Minimum full raise equals the size of the last full bet/raise.
- A short all-in (below the minimum raise) is legal but does **not** reopen
  betting for the caller, who may only call or fold.
- Stacks never go negative.
- A player cannot bet or raise against an opponent who can no longer contest
  chips (already all-in).
- Unmatched excess is refunded to the raiser when a shorter stack calls.
- Split pots split evenly; an odd chip goes deterministically to the non-dealer.
- Within a level the total of both stacks plus the pot is conserved.

## 3. Level lifecycle (Approved)

Each character has five illustrations:

- **Images 1–4** are playable levels.
- **Image 5** is the victory reward; reaching it means the character is defeated.
- There is no fifth playable level.

Every playable level begins with:

- Player: 500 chips.
- Opponent: 500 chips.
- Empty pot, fresh deck and hand state.

Within a level, chips carry over between hands. After a hand is completely
settled (including all split-pot distribution and unmatched-bet refunds):

- **Opponent busts (0 chips):**
  - Levels 1–3: advance exactly one level, reset both stacks to 500.
  - Level 4: enter the victory state and display image 5.
- **Player busts (0 chips):**
  - Levels 2–4: move back exactly one level, reset both stacks to 500.
  - Level 1: remain at level 1 and offer an unlimited free retry.

A player temporarily reaching zero chips during an all-in is not yet defeated;
transitions are evaluated only after full settlement. A normal hand win does
not advance the image unless the opponent's stack is exhausted.

On a level transition, all level-specific transient state is cleared: pot and
contributions, hand and deck, discard selection and replacement indicators,
pending opponent decisions, animation callbacks, and previous hand-result flags.
The selected character and opponent profile are preserved.

The level transition is a single explicit, testable function
(`internal/run.ResolveBust`), not scattered conditions in rendering code.

## 4. Victory screen (Approved)

After defeating the opponent on level 4:

- Display image 5.
- Show the exact heading **"You won!"**.
- Do not deal another hand, run betting, or run opponent decisions.
- Mark the character **COMPLETED** immediately and retain Gallery images 2–5.
- No extra hand or victory is required after reaching image 5.

A small, dismissible overlay offers:

- **Play again** — start a new run with the same character at image 1, 500 chips each, fresh state.
- **Character selection.**

Closing the overlay lets the player inspect and scroll image 5; `Space` and a
visible footer hint reopen the victory actions. The gameplay card drawer is not
reused in the victory state.

## 5. Leaving, pausing, and persistence (Approved)

Gallery is an approved addition to the Grand Riviera Hotel collection. Its
implementation and controls are described in [GALLERY.md](GALLERY.md).

A fresh run starts at image 1 with 500 chips each, including after victory,
replay, and quitting/reopening the application. In the pause menu, **Resume**
continues the active run; **Quit to Main Menu** asks for confirmation and, when
confirmed, abandons the run (returning to character selection with no hidden
resumable match). Gallery viewing does not resume or advance a run, change
hands/chips/stage, or award progress.

Permanently retained, through separate authorities:

- Cumulative locally earned Gallery images 2, 3 and 4, awarded individually on
  their legitimate stage transition; image 1 is public and never counted.
- Image 5 and **COMPLETED**, awarded at the final victory transition. Completion
  contributes four Gallery images, not five. No additional hand is required.
- User preferences.

Each earned transition is saved immediately through the normal safe-save path.
Later losses, replays and updates cannot revoke earned images. These rules are
identical for every character.

Not retained: current level, current hand/chips, or an unfinished run — these
are in-memory only and are discarded when a run is abandoned, the game is quit,
or the application restarts. Completion does not skip gameplay levels. Pause,
help and settings retain the current run; confirming **Quit to Main Menu** or
**Quit** abandons it, and starting a character afterward begins a completely
fresh run. Gallery reads independent progress and the same artwork as
gameplay.

The character-selection action area includes Continue, Gallery, Title screen,
and Settings. Gallery remains available when empty. Completed cards show a
compact gold COMPLETED label above the face. Locked Gallery slots never render art.

Save version 4 references stable collection (`grand-riviera-hotel`), character
and image identifiers. Migration preserves version 1–3 completion flags and
preferences with a versioned backup; reliable completion becomes images 2–5.
Historical intermediate-stage fields were not durable gameplay proof, so they
cannot be reconstructed. Selection and development fixtures never imply earned images. Forced developer busts/stage skips taint the
run; a fresh real replay at image 1 can earn again. Implicit DEV/demo saves use a
separate namespace. Saves are not synced between computers.

## 6. Tuning defaults (not approved rules)

These are starting values, kept configurable and recorded separately:

| Value | Default |
|---|---|
| Ante | 25 chips per player |
| Bet adjustment step | 50 chips |
| Minimum opening bet | 50 chips |

The 500-chip starting stack and the level rules in sections 1–5 are approved;
the three values in the table above are tuning defaults that may change after
playtesting. This 500-chip value supersedes the earlier 1,000-chip starting
stack, which now appears only in historical reports and recordings.

## 7. Terminology (Approved)

- **Chips** are fictional game points, not money or cryptocurrency.
- **KEEP** = retaining an individual card.
- **DISCARD / EXCHANGE** = replacing a selected card.
- **FOLD** = abandoning the entire hand (never a per-card label).
- The draw confirmation reads "Exchange N cards" (or "Keep all" when none selected).

## 8. Showdown result and hand inspection (Approved)

When a hand reaches showdown, the result stays on screen until the player
chooses **Continue**; it is never auto-dismissed. The result screen shows:

- A prominent heading with the opponent's real name (e.g. **AMY'S HAND**)
  and the opponent's five cards, all shown together for inspection.
- The engine's evaluated hands and the authoritative outcome, e.g.
  "Amy wins", "Amy's hand: Three of a kind — Queens", and
  "Your hand: Two pair — Aces and Tens", with kickers when the categories match.

**Show my hand** toggles the same five card positions between the opponent's
hand and **YOUR HAND** without changing engine state, re-settling the pot, or
replaying any sound. **Continue** then advances exactly once, per the level
lifecycle in section 3.

When a hand ends by either player folding, the opponent's hidden cards are
**never** revealed; only clear fold-result feedback is shown.
