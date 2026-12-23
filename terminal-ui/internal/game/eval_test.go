package game

import "testing"

func mustHand(t *testing.T, text string) [5]Card {
	t.Helper()
	h, err := ParseHand(text)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestInternalEvaluatorRecognizesEveryHighPokerCategory(t *testing.T) {
	e := InternalEvaluator{}
	cases := []struct {
		hand string
		want Category
	}{
		{"As Ks Qs Js Ts", StraightFlush},
		{"9s 9h 9d 9c 2s", FourOfAKind},
		{"Ks Kh Kd 2c 2s", FullHouse},
		{"As Js 8s 4s 2s", Flush},
		{"9s 8h 7d 6c 5s", Straight},
		{"Qs Qh Qd 7c 2s", ThreeOfAKind},
		{"Js Jh 4d 4c 2s", TwoPair},
		{"Ts Th 8d 4c 2s", OnePair},
		{"As Jh 8d 4c 2s", HighCard},
	}
	for _, tc := range cases {
		score, err := e.Evaluate(mustHand(t, tc.hand))
		if err != nil {
			t.Fatalf("%s: %v", tc.hand, err)
		}
		if score.Category != tc.want {
			t.Fatalf("%s: got %s want %s", tc.hand, score.Category, tc.want)
		}
	}
}

func TestWheelIsFiveHighStraightAndLosesToSixHigh(t *testing.T) {
	e := InternalEvaluator{}
	wheel, err := e.Evaluate(mustHand(t, "As 2h 3d 4c 5s"))
	if err != nil {
		t.Fatal(err)
	}
	six, err := e.Evaluate(mustHand(t, "2s 3h 4d 5c 6s"))
	if err != nil {
		t.Fatal(err)
	}
	if wheel.Category != Straight || wheel.Tiebreak[0] != 5 || Compare(wheel, six) >= 0 {
		t.Fatalf("wheel=%+v six=%+v", wheel, six)
	}
}

func TestEvaluatorTieBreakersAndSuitsNeverBreakTie(t *testing.T) {
	e := InternalEvaluator{}
	cases := []struct{ lower, higher string }{
		{"As Ah Kd Kc 2s", "As Ah Kd Kc 3s"},
		{"Qs Qh Qd 9c 2s", "Ks Kh Kd 3c 2s"},
		{"As Jh 8d 4c 2s", "As Qh 8d 4c 2s"},
		{"8s 8h Ad 7c 2s", "9s 9h 3d 2c As"},
	}
	for _, tc := range cases {
		lo, _ := e.Evaluate(mustHand(t, tc.lower))
		hi, _ := e.Evaluate(mustHand(t, tc.higher))
		if Compare(lo, hi) >= 0 {
			t.Fatalf("expected %s < %s: %+v %+v", tc.lower, tc.higher, lo, hi)
		}
	}
	spades, _ := e.Evaluate(mustHand(t, "As Kh Qd Jc 9s"))
	hearts, _ := e.Evaluate(mustHand(t, "Ah Ks Qc Jd 9h"))
	if Compare(spades, hearts) != 0 {
		t.Fatal("suits broke a tie")
	}
}

func TestEvaluatorRejectsDuplicateCards(t *testing.T) {
	e := InternalEvaluator{}
	if _, err := e.Evaluate(mustHand(t, "As As Qd Jc 9s")); err == nil {
		t.Fatal("duplicate cards accepted")
	}
}
