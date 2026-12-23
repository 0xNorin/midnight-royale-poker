package run

import "testing"

func TestRoyalScore(t *testing.T) {
	cases := []struct {
		name                        string
		lostHands, lostStages, want int
	}{
		{"perfect run", 0, 0, 10000},
		{"one lost hand", 1, 0, 9750},
		{"four lost hands", 4, 0, 9000},
		{"one lost stage", 0, 1, 9000},
		{"hand and stage", 2, 1, 8500},
		{"exact zero", 40, 0, 0},
		{"floored below zero", 100, 100, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := RoyalScore(c.lostHands, c.lostStages); got != c.want {
				t.Fatalf("RoyalScore(%d, %d) = %d, want %d", c.lostHands, c.lostStages, got, c.want)
			}
		})
	}
}
