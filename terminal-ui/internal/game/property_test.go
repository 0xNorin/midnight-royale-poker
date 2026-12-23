package game

import (
	"math/rand"
	"os"
	"slices"
	"testing"
)

// Independent oracle: sort five ranks and classify the runs of equal
// neighbours. No rank histogram, group sort or production scoring helpers.
func referenceScore(hand [5]Card) Score {
	var ranks [5]int
	flush := true
	for i, c := range hand {
		ranks[i] = int(c.Rank)
		flush = flush && c.Suit == hand[0].Suit
	}
	slices.Sort(ranks[:])
	var buckets [5][]int
	straight := true
	for i := 4; i >= 0; {
		j := i - 1
		for j >= 0 && ranks[j] == ranks[i] {
			j--
		}
		buckets[i-j] = append(buckets[i-j], ranks[i])
		if i-j != 1 || ranks[i] != ranks[0]+i {
			straight = false
		}
		i = j
	}
	high := ranks[4]
	if ranks == [5]int{2, 3, 4, 5, 14} {
		straight = true
		high = 5
	}
	var s Score
	switch {
	case straight:
		s.Category = Straight
		if flush {
			s.Category = StraightFlush
		}
		s.Tiebreak[0] = high
		return s
	case len(buckets[4]) == 1:
		s.Category = FourOfAKind
	case len(buckets[3]) == 1 && len(buckets[2]) == 1:
		s.Category = FullHouse
	case flush:
		s.Category = Flush
	case len(buckets[3]) == 1:
		s.Category = ThreeOfAKind
	case len(buckets[2]) == 2:
		s.Category = TwoPair
	case len(buckets[2]) == 1:
		s.Category = OnePair
	default:
		s.Category = HighCard
	}
	n := 0
	for i := 4; i > 0; i-- {
		n += copy(s.Tiebreak[n:], buckets[i])
	}
	return s
}

func TestEveryFiveCardHand(t *testing.T) {
	if os.Getenv("MR_DEEP") == "" {
		t.Skip("make deep")
	}
	deck := StandardDeck()
	var counts [9]int
	var hand [5]Card
	var visit func(int, int)
	visit = func(i, start int) {
		if i < 5 {
			for j := start; j <= len(deck)-(5-i); j++ {
				hand[i] = deck[j]
				visit(i+1, j+1)
			}
			return
		}
		got, err := (InternalEvaluator{}).Evaluate(hand)
		if want := referenceScore(hand); err != nil || got != want {
			t.Fatalf("%v: got %+v (%v), want %+v", hand, got, err, want)
		}
		counts[got.Category]++
	}
	visit(0, 0)
	if counts != [9]int{1302540, 1098240, 123552, 54912, 10200, 5108, 3744, 624, 40} {
		t.Fatal(counts)
	}
}

func TestRandomMatches(t *testing.T) {
	runs := 512
	if os.Getenv("MR_DEEP") != "" {
		runs = 20000
	}
	var seen [5]bool
	for seed := int64(1); seed <= int64(runs); seed++ {
		r := rand.New(rand.NewSource(seed))
		cfg := DefaultConfig()
		cfg.StartingStack = 1 + r.Intn(1000)
		cfg.StartingDealer = Player(r.Intn(2))
		g, err := New(cfg, NewSeededRNG(seed))
		if err != nil {
			t.Fatal(err)
		}
		err = g.StartHand()
		for step := 0; ; step++ {
			stacks, pot := g.Stacks(), g.Pot()
			if err != nil || step > 5000 || min(stacks[0], stacks[1], pot) < 0 || stacks[0]+stacks[1]+pot != 2*cfg.StartingStack || !g.CardsUnique() {
				t.Fatalf("seed %d step %d: %v %+v", seed, step, err, g.Snapshot(Human))
			}
			if g.Phase() == MatchResult {
				if min(stacks[0], stacks[1]) != 0 || pot != 0 {
					t.Fatal(seed, stacks, pot)
				}
				break
			}
			p := g.Actor()
			switch g.Phase() {
			case HandResult:
				if !g.Result().Settled || pot != 0 {
					t.Fatal(seed, g.Result())
				}
				err = g.NextHand()
			case Drawing:
				err = g.Draw(p, r.Perm(5)[:r.Intn(6)], g.Token())
			case BettingBeforeDraw, BettingAfterDraw:
				legal := g.LegalActions(p)
				if len(legal) == 0 {
					t.Fatal(seed, g.Snapshot(p))
				}
				a := legal[r.Intn(len(legal))]
				seen[a] = true
				amount := 0
				if a == Bet || a == Raise {
					hi, lo := g.MaxCommitTo(p), g.MinBet()
					if a == Raise {
						lo = g.MinRaiseTo(p)
					}
					amount = hi
					if hi > lo && r.Intn(3) != 0 {
						amount = lo + r.Intn(hi-lo)
					}
				}
				err = g.Act(p, a, amount, g.Token())
			default:
				t.Fatal(seed, g.Phase())
			}
		}
	}
	if slices.Contains(seen[:], false) {
		t.Fatal(seen)
	}
}

// Boundary hands include an ace used low, a full house and two pairs.
func TestReferenceBoundaries(t *testing.T) {
	for _, tc := range []struct {
		text  string
		score Score
	}{
		{"As 2h 3d 4c 5s", Score{Straight, [5]int{5}}},
		{"Ks Kh Kd 7c 7s", Score{FullHouse, [5]int{13, 7}}},
		{"As Ah Kd Kc 5s", Score{TwoPair, [5]int{14, 13, 5}}},
		{"2c 3c 4c 6c 6d", Score{OnePair, [5]int{6, 4, 3, 2}}},
	} {
		hand, err := ParseHand(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		got, err := (InternalEvaluator{}).Evaluate(hand)
		if err != nil || got != tc.score || referenceScore(hand) != tc.score {
			t.Fatal(hand, got, err)
		}
	}
}
