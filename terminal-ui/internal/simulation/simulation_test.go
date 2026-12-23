package simulation

import (
	"context"
	"reflect"
	"testing"

	"midnight-royale/internal/opponent"
)

func TestSimulationIsDeterministicAndConservesChips(t *testing.T) {
	cfg := Config{Matches: 20, MaxHandsPerMatch: 120, Seed: 9001}
	profile := opponent.DefaultProfiles()[6]
	one, err := Run(context.Background(), profile, cfg)
	if err != nil {
		t.Fatal(err)
	}
	two, err := Run(context.Background(), profile, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(one.WithoutLatency(), two.WithoutLatency()) {
		t.Fatalf("deterministic runs differ:\n%+v\n%+v", one, two)
	}
	if one.Matches != cfg.Matches || one.Hands < one.Matches || one.ChipConservationFailures != 0 {
		t.Fatalf("invalid result: %+v", one)
	}
}

func TestDifficultySuiteReportsEveryBandAndNoFoldEverythingPolicy(t *testing.T) {
	results, err := RunDifficultySuite(context.Background(), Config{Matches: 12, MaxHandsPerMatch: 80, Seed: 77})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 {
		t.Fatalf("difficulty results=%d", len(results))
	}
	for _, result := range results {
		if result.Decisions == 0 || result.FoldRate >= 0.90 || result.MeanDecisionMicros < 0 {
			t.Fatalf("degenerate result: %+v", result)
		}
	}
}
