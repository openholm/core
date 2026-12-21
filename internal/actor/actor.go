// Package actor carries who makes a change through a context. It sits below module and site so both can read it;
// module re-exports it as module.Actor.
package actor

import "context"

// Actor is who makes a change: the signed-in user and, when they act through a personal access token, its id
// (0 for a browser session).
type Actor struct {
	UserID, TokenID int64
}

type key struct{}

// With returns ctx carrying a.
func With(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, key{}, a)
}

// From returns the actor ctx carries; the zero Actor when it carries none.
func From(ctx context.Context) Actor {
	a, _ := ctx.Value(key{}).(Actor)
	return a
}
