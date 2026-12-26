package adminapi

import (
	"context"

	"openholm.com/core/events"
	"openholm.com/core/module"
)

// emitContent is the one place that announces a change of an entry: every core write of
// an entry goes through it, so subscribers see the same event whichever operation made the change.
// Call it after the write succeeded; a nil bus drops the event.
func (d Deps) emitContent(ctx context.Context, name string, siteID int64, typ string, e module.Entry) {
	d.Events.Publish(ctx, events.Event{
		Name: name, SiteID: siteID, Type: typ, Doc: e.DocID, Entry: e.ID, Locale: e.Locale, Version: e.Version,
	})
}

// emit announces a change of e, an entry of the call's type and site.
func (c collCall) emit(name string, e module.Entry) {
	c.d.emitContent(c.ctx, name, c.site.ID, c.def.Type, e)
}
