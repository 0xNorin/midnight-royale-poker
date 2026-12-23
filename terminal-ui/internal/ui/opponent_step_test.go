package ui

import (
	"context"
	"errors"

	"midnight-royale/internal/game"
)

// applyOpponentDecision plays the opponent's turn synchronously, without the
// thinking delay the live command adds.
func (m *Model) applyOpponentDecision(ctx context.Context) error {
	if m.Game == nil || m.Bot == nil || m.Game.Actor() != game.Opponent {
		return errors.New("ui: opponent has no current decision")
	}
	view := m.decisionView()
	var err error
	switch m.Game.Phase() {
	case game.Drawing:
		var indexes []int
		indexes, err = m.Bot.ChooseDraw(ctx, view)
		if err == nil {
			err = m.Game.Draw(game.Opponent, indexes, m.Game.Token())
		}
	case game.BettingBeforeDraw, game.BettingAfterDraw:
		var action game.Action
		var amount int
		action, amount, err = m.Bot.ChooseBet(ctx, view)
		if err == nil {
			err = m.Game.Act(game.Opponent, action, amount, m.Game.Token())
		}
	default:
		err = errors.New("ui: opponent decision requested in non-decision phase")
	}
	if err != nil {
		return err
	}
	m.syncEnginePresentation()
	return nil
}
