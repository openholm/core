package adminapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/events"
	"openholm.com/core/site"
)

// HostOut is a host of a site (Domain section).
type HostOut struct {
	Host    string `json:"host"`
	Primary bool   `json:"primary" doc:"Links, search results and the sitemap use it; the other hosts answer 301 to it"`
}

type hostsOut struct {
	Body struct {
		Hosts []HostOut `json:"hosts" nullable:"false" doc:"The primary host first, then the others sorted"`
	}
}

type addHostIn struct {
	Site int64 `path:"site"`
	Body struct {
		Host string `json:"host" minLength:"1" maxLength:"260" doc:"A host name, like www.example.com; :443 and :80 are dropped"`
	}
}

type removeHostIn struct {
	Site int64  `path:"site"`
	Host string `path:"host"`
}

type primaryHostIn struct {
	Site int64 `path:"site"`
	Body struct {
		Host string `json:"host" minLength:"1" maxLength:"260"`
	}
}

// addHost runs the app's checks (Deps.AddHost), else stores the cleaned host; it returns the stored form.
func (d Deps) addHost(ctx context.Context, siteID int64, raw string) (string, error) {
	if d.AddHost != nil {
		return d.AddHost(ctx, siteID, raw)
	}
	h, err := site.CleanHost(raw)
	if err != nil {
		return "", err
	}
	if err := d.Sites.AddHost(ctx, siteID, h); err != nil {
		return "", err
	}
	d.Events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
	return h, nil
}

// removeHost runs Deps.RemoveHost, else the site store's.
func (d Deps) removeHost(ctx context.Context, siteID int64, host string) error {
	if d.RemoveHost != nil {
		return d.RemoveHost(ctx, siteID, host)
	}
	if err := d.Sites.RemoveHost(ctx, siteID, host); err != nil {
		return err
	}
	d.Events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
	return nil
}

// setPrimaryHost runs Deps.SetPrimaryHost, else the site store's.
func (d Deps) setPrimaryHost(ctx context.Context, siteID int64, host string) error {
	if d.SetPrimaryHost != nil {
		return d.SetPrimaryHost(ctx, siteID, host)
	}
	if err := d.Sites.SetPrimaryHost(ctx, siteID, host); err != nil {
		return err
	}
	d.Events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
	return nil
}

// hostsOf lists the hosts of the site, the primary one first.
func hostsOf(ctx context.Context, d Deps, siteID int64) (*hostsOut, error) {
	s, err := d.Sites.ByID(ctx, siteID)
	if err != nil {
		return nil, fail(ctx, "site", err)
	}
	hs, err := d.Sites.Hosts(ctx, siteID)
	if err != nil {
		return nil, fail(ctx, "hosts", err)
	}
	out := &hostsOut{}
	out.Body.Hosts = make([]HostOut, 0, len(hs))
	for _, h := range hs {
		out.Body.Hosts = append(out.Body.Hosts, HostOut{Host: h, Primary: h == s.PrimaryHost})
	}
	slices.SortStableFunc(out.Body.Hosts, func(a, b HostOut) int {
		switch {
		case a.Primary == b.Primary:
			return 0
		case a.Primary:
			return -1
		}
		return 1
	})
	return out, nil
}

// hostOfSite reports whether host, as typed, is already a host of the site.
func hostOfSite(ctx context.Context, d Deps, siteID int64, raw string) bool {
	h, err := site.CleanHost(raw)
	if err != nil {
		return false
	}
	hs, err := d.Sites.Hosts(ctx, siteID)
	return err == nil && slices.Contains(hs, h)
}

func registerHostsOps(api huma.API, d Deps) {
	tags := []string{"hosts"}
	// Owners only (constraints: Hosts Access{Owner: true}); SiteMember resolves {site}, which an owner always passes.
	access := Access{Owner: true, SiteMember: true, Token: TokenSettings}
	never := Access{Owner: true, SiteMember: true} // a removal is never for a token

	Register(api, access, huma.Operation{
		OperationID: "hosts-list", Method: http.MethodGet, Path: "/sites/{site}/hosts", Tags: tags,
		Summary: "The hosts of the site, the primary one first",
	}, func(ctx context.Context, _ *siteParam) (*hostsOut, error) {
		st, _ := SiteFrom(ctx)
		return hostsOf(ctx, d, st.ID)
	})

	Register(api, access, huma.Operation{
		OperationID: "hosts-add", Method: http.MethodPost, Path: "/sites/{site}/hosts", Tags: tags,
		Summary:       "Add a host (an alias or a new domain); it answers at once, the TLS ask endpoint included",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *addHostIn) (*hostsOut, error) {
		st, _ := SiteFrom(ctx)
		if _, err := d.addHost(ctx, st.ID, in.Body.Host); err != nil {
			// A code per refusal: the admin says it in its own words.
			var code, msg string
			switch {
			case errors.Is(err, site.ErrHostTaken) && hostOfSite(ctx, d, st.ID, in.Body.Host):
				code, msg = "host_here", "This is already an address of this site."
			case errors.Is(err, site.ErrHostTaken):
				code, msg = "host_taken", "Another site uses this address. Remove it there first."
			case errors.Is(err, site.ErrAdminHost):
				code, msg = "host_admin", "This is the address of the admin."
			case errors.Is(err, site.ErrInvalidHost):
				code, msg = "host_invalid", "Not an address. Type a host name like www.example.com."
			case errors.Is(err, site.ErrNotFound):
				return nil, problem(http.StatusNotFound, "not_found", "site not found")
			default:
				return nil, fail(ctx, "add host", err)
			}
			return nil, problem(http.StatusUnprocessableEntity, code, "the address cannot be added", fieldErr("/host", msg))
		}
		return hostsOf(ctx, d, st.ID)
	})

	Register(api, never, huma.Operation{
		OperationID: "hosts-remove", Method: http.MethodDelete, Path: "/sites/{site}/hosts/{host}", Tags: tags,
		Summary: "Remove a host; visitors on it get an error. The primary and the last host stay (409).",
	}, func(ctx context.Context, in *removeHostIn) (*hostsOut, error) {
		st, _ := SiteFrom(ctx)
		if err := d.removeHost(ctx, st.ID, in.Host); err != nil {
			switch {
			case errors.Is(err, site.ErrNoSuchHost):
				return nil, problem(http.StatusNotFound, "not_found", "not a host of this site")
			case errors.Is(err, site.ErrLastHost):
				return nil, problem(http.StatusConflict, "host_last", "A site needs at least one address.")
			case errors.Is(err, site.ErrPrimaryHost):
				return nil, problem(http.StatusConflict, "host_primary", "This is the primary address. Make another address primary first.")
			}
			return nil, fail(ctx, "remove host", err)
		}
		return hostsOf(ctx, d, st.ID)
	})

	Register(api, access, huma.Operation{
		OperationID: "hosts-primary", Method: http.MethodPut, Path: "/sites/{site}/hosts/primary", Tags: tags,
		Summary: "Make a host of the site primary: absolute URLs, canonical and sitemap use it; the other hosts answer 301 to it",
	}, func(ctx context.Context, in *primaryHostIn) (*hostsOut, error) {
		st, _ := SiteFrom(ctx)
		if err := d.setPrimaryHost(ctx, st.ID, site.NormalizeHost(in.Body.Host)); err != nil {
			if errors.Is(err, site.ErrNoSuchHost) {
				return nil, problem(http.StatusNotFound, "not_found", "not a host of this site")
			}
			return nil, fail(ctx, "set primary host", err)
		}
		return hostsOf(ctx, d, st.ID)
	})
}
