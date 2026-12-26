package app

import (
	"context"

	"openholm.com/core/events"
	"openholm.com/core/live"
)

// livePriority runs after the caches' drops: a tab that reads again at once sees the change everywhere.
const livePriority = cachePriority + 1

// subscribeLive passes what the open admin tabs follow to their streams, in every copy of Openholm on the database.
func (a *App) subscribeLive() {
	for _, name := range live.Names {
		a.events.SubscribeEverywhere(name, livePriority, func(_ context.Context, e events.Event) { a.live.Publish(live.FromEvent(e)) })
	}
}
