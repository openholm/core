package adminapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/module"
)

// CountsOut are the numbers of the admin's bell and its rail's Inbox badge, read often: the same numbers as the
// manifest's inbox and scheduled badges, and nothing else.
type CountsOut struct {
	InboxUnread     int `json:"inboxUnread" doc:"Unread messages of the site's Inbox; 0 when the person does not see the Inbox or its module is off"`
	ScheduledFailed int `json:"scheduledFailed" doc:"Failed scheduled runs the person sees"`
}

type countsResp struct{ Body CountsOut }

func registerCountsOps(api huma.API, d Deps) {
	Register(api, Access{SiteMember: true}, huma.Operation{
		OperationID: "counts-get", Method: http.MethodGet, Path: "/sites/{site}/counts", Tags: []string{"manifest"},
		Summary: "The numbers of the admin's bell: unread Inbox messages and failed scheduled runs",
	}, func(ctx context.Context, _ *siteParam) (*countsResp, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		unread, err := d.inboxUnread(ctx, u, st.ID)
		if err != nil {
			return nil, fail(ctx, "inbox count", err)
		}
		_, failed := d.scheduleCount(ctx, u, st)
		return &countsResp{Body: CountsOut{InboxUnread: unread, ScheduledFailed: failed}}, nil
	})
}

// inboxUnread is the count of the module badge of the Inbox item (messages/inbox) when u sees that item on the site:
// its module is on and u holds its permission. The badge is not asked otherwise.
func (d Deps) inboxUnread(ctx context.Context, u auth.User, siteID int64) (int, error) {
	items, err := d.menu(ctx, siteID)
	if err != nil {
		return 0, err
	}
	for _, it := range items {
		if it.Section != module.SectionMessages || it.ID != "inbox" {
			continue
		}
		if it.Owner && !u.IsOwner {
			return 0, nil
		}
		if it.Perm != "" {
			ok, err := userCan(ctx, d, u, siteID, it.Perm)
			if err != nil || !ok {
				return 0, err
			}
		}
		for _, b := range d.Badges {
			if b.Section == it.Section && b.Item == it.ID {
				n, _ := b.Count(ctx, siteID, u.ID)
				return max(n, 0), nil
			}
		}
	}
	return 0, nil
}
