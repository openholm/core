package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/live"
	"openholm.com/core/site"
)

// liveBeat is how often a stream shows it is alive and checks its session again (tests shorten it).
var liveBeat = 25 * time.Second

// liveBeatText is an event of its own, not a comment: a script sees no comments, and the admin tells by the beats that
// the connection did not go dead without a word (a laptop that slept).
const liveBeatText = "event: beat\ndata: 1\n\n"

// liveWrite is how long one write to a stream may take: a reader that is gone without a word ends its stream.
const liveWrite = 10 * time.Second

func registerLiveOps(api huma.API, d Deps) {
	Register(api, Access{SiteMember: true}, huma.Operation{
		OperationID: "live-events", Method: http.MethodGet, Path: "/sites/{site}/events", Tags: []string{"manifest"},
		Summary: "What changes on the site, as it happens (server-sent events)",
		Description: "Each message is a JSON object: name (" + strings.Join(live.Names, ", ") + " or " + live.Resync +
			": read everything again) and, when known, type, doc, entry, locale and version. It carries no data and only " +
			"what the person may read.",
		Responses: map[string]*huma.Response{"200": {
			Description: "The stream; it ends with the session or the person's role on the site",
			Content:     map[string]*huma.MediaType{"text/event-stream": {Schema: &huma.Schema{Type: "string"}}},
		}},
	}, func(ctx context.Context, _ *siteParam) (*huma.StreamResponse, error) {
		if d.Live == nil {
			return nil, problem(http.StatusNotFound, "not_found", "no live events here")
		}
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		token := reqFrom(ctx).cookie
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			r, w := humachi.Unwrap(hc)
			d.stream(r.Context(), w, u, st, token)
		}}, nil
	})
}

// stream writes the signals of st that u may know about until the client leaves, the hub closes or the session of
// token ends.
func (d Deps) stream(ctx context.Context, w http.ResponseWriter, u auth.User, st site.Site, token string) {
	sub := d.Live.Subscribe(st.ID)
	defer sub.Close()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no") // nginx would hold the messages back
	rc := http.NewResponseController(w)
	defer rc.SetWriteDeadline(time.Time{})
	send := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(liveWrite)) // not every writer has deadlines
		if _, err := w.Write([]byte(text)); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(": ok\n\n") {
		return
	}
	beat := time.NewTicker(liveBeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.Done():
			return
		case <-sub.Wake():
			for _, s := range sub.Take() {
				if !d.maySignal(ctx, u, st, s) {
					continue
				}
				b, err := json.Marshal(s)
				if err != nil {
					continue
				}
				if !send("data: " + string(b) + "\n\n") {
					return
				}
			}
		case <-beat.C:
			fresh, ok := d.stillIn(ctx, token, st.ID)
			if !ok || !send(liveBeatText) {
				return
			}
			u = fresh
		}
	}
}

// stillIn reads the user of the session token again, without extending it; ok is false once the session or the user's
// place on the site is gone. When the database cannot say, the stream ends too: the client comes back.
func (d Deps) stillIn(ctx context.Context, token string, siteID int64) (u auth.User, ok bool) {
	u, err := d.Auth.SessionPeek(ctx, token)
	if err == nil {
		ok, err = isMember(ctx, d, u, siteID)
	}
	if err != nil && !errors.Is(err, auth.ErrNoSession) && ctx.Err() == nil {
		slog.ErrorContext(ctx, "adminapi: live events: session", "err", err)
	}
	return u, ok && err == nil
}

// maySignal reports whether u may know of s on st: what the reads behind it would allow. A failure is logged and
// counts as no.
func (d Deps) maySignal(ctx context.Context, u auth.User, st site.Site, s live.Signal) bool {
	switch {
	case s.Name == live.Resync:
		return true
	case !slices.Contains(live.Names, s.Name):
		return false
	case s.Name == events.JobsChanged:
		return u.IsOwner
	case strings.HasPrefix(s.Name, "forms."):
		ok, err := d.seesInbox(ctx, u, st.ID)
		if err != nil {
			slog.ErrorContext(ctx, "adminapi: live events: inbox access", "err", err)
		}
		return ok && err == nil
	}
	// content.* and schedules.changed: the type's list.
	for _, def := range d.collections() {
		if def.Type != s.Type {
			continue
		}
		on, err := d.moduleOn(ctx, st.ID, OwnedCollection, def.Type)
		if err != nil {
			slog.ErrorContext(ctx, "adminapi: live events: module switch", "err", err)
			return false
		}
		return on && collCall{ctx: ctx, d: d, def: def, user: u, site: st}.canView()
	}
	return false
}
