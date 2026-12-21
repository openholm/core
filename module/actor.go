package module

import (
	"context"

	"openholm.com/core/internal/actor"
)

// Actor is who makes a change: the signed-in user and, when they act through a personal access token, its id
// (0 for a browser session).
type Actor = actor.Actor

// WithActor returns ctx carrying a.
func WithActor(ctx context.Context, a Actor) context.Context { return actor.With(ctx, a) }

// ActorFrom returns the actor ctx carries; the zero Actor when it carries none.
func ActorFrom(ctx context.Context) Actor { return actor.From(ctx) }
