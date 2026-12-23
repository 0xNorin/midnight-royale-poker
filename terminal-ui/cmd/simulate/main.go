// Command simulate runs headless matches for balancing the opponents and the
// pacing. It is a development tool and is not part of the game binary.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"midnight-royale/internal/simulation"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "simulate:", err)
		os.Exit(1)
	}
}

func run() error {
	matches := flag.Int("matches", 300, "headless matches per difficulty")
	seed := flag.Int64("seed", 20260908, "deterministic seed")
	maxHands := flag.Int("max-hands", 200, "maximum hands per match")
	levels := flag.Int("study-levels", 0, "if >0, run the pacing study with this many single-level matches per character/policy")
	attempts := flag.Int("study-attempts", 0, "full multi-level attempts per character/policy for -study-levels")
	stack := flag.Int("study-stack", 0, "override starting stack for -study-levels (0 = default)")
	flag.Parse()

	var results any
	var err error
	if *levels > 0 {
		results, err = simulation.RunStudy(context.Background(), simulation.StudyConfig{
			LevelMatches: *levels, Attempts: *attempts,
			MaxHandsPerLevel: 150, MaxHandsPerAttempt: 400,
			Seed: *seed, Stack: *stack,
		})
	} else {
		results, err = simulation.RunDifficultySuite(context.Background(), simulation.Config{Matches: *matches, MaxHandsPerMatch: *maxHands, Seed: *seed})
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(results)
}
