package run

import "testing"

func TestResolveBustTransitions(t *testing.T) {
	cases := []struct {
		name         string
		level        int
		playerBusted bool
		wantKind     Kind
		wantLevel    int
	}{
		{"advance from 1", 1, false, Advance, 2},
		{"advance from 2", 2, false, Advance, 3},
		{"advance from 3", 3, false, Advance, 4},
		{"victory from 4", 4, false, Victory, 5},
		{"retreat from 4", 4, true, Retreat, 3},
		{"retreat from 3", 3, true, Retreat, 2},
		{"retreat from 2", 2, true, Retreat, 1},
		{"retry at 1", 1, true, Retry, 1},
		{"clamp below 1", 0, true, Retry, 1},
		{"clamp above 5", 6, false, Victory, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ResolveBust(c.level, c.playerBusted)
			if got.Kind != c.wantKind || got.NextLevel != c.wantLevel {
				t.Fatalf("ResolveBust(%d, %v) = %+v, want %s/%d", c.level, c.playerBusted, got, c.wantKind, c.wantLevel)
			}
		})
	}
}

func TestNeverAboveVictoryOrBelowMin(t *testing.T) {
	for level := -3; level <= 8; level++ {
		for _, busted := range []bool{false, true} {
			got := ResolveBust(level, busted)
			if got.NextLevel < MinLevel || got.NextLevel > VictoryLevel {
				t.Fatalf("ResolveBust(%d, %v) produced level %d out of range", level, busted, got.NextLevel)
			}
			if got.NextLevel == VictoryLevel && got.Kind != Victory {
				t.Fatalf("victory level without victory kind: %+v", got)
			}
		}
	}
}
