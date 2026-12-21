package adminapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/settings"
	"openholm.com/core/site"
)

// SiteLocaleOut is one language of a site.
type SiteLocaleOut struct {
	Code   string `json:"code"`
	Hidden bool   `json:"hidden" doc:"Its pages answer 404; editors still see it"`
}

// SiteOut is a site in the Sites list.
type SiteOut struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Host            string          `json:"host" doc:"The primary host"`
	DefaultLocale   string          `json:"defaultLocale"`
	Theme           string          `json:"theme"`
	URLMode         string          `json:"urlMode" enum:"unprefixed,prefixed" doc:"unprefixed: the default language has no prefix in addresses; prefixed: every language has one"`
	Locales         []SiteLocaleOut `json:"locales" nullable:"false" doc:"In the site's order, the default first"`
	LastPublishedAt *string         `json:"lastPublishedAt" doc:"Newest publication of any entry in any language; null when none"`
}

// LocaleOut is a row of the Languages screen.
type LocaleOut struct {
	Code      string `json:"code"`
	Default   bool   `json:"default"`
	Hidden    bool   `json:"hidden"`
	Documents int    `json:"documents" doc:"Entries in this language, of every type"`
}

// ThemeOut is a compiled theme.
type ThemeOut struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	// MissingModules are the modules the theme requires that are off on the site.
	MissingModules []string `json:"missingModules" nullable:"false" doc:"Modules the theme requires that are off on the site; empty without a site"`
}

type sitesListOut struct{ Body []SiteOut }
type siteOneOut struct{ Body SiteOut }
type localesOut struct{ Body []LocaleOut }
type themesOut struct{ Body []ThemeOut }

type createSiteIn struct {
	Body struct {
		Name          string `json:"name" minLength:"1" maxLength:"200"`
		Host          string `json:"host" minLength:"1" maxLength:"253" doc:"A host name, like blog.example.com"`
		DefaultLocale string `json:"defaultLocale" minLength:"1" maxLength:"3" doc:"Short language code, like en"`
		Theme         string `json:"theme" minLength:"1" maxLength:"100" doc:"An installed theme, see GET /themes"`
		URLMode       string `json:"urlMode,omitempty" required:"false" enum:"unprefixed,prefixed" default:"unprefixed" doc:"unprefixed: the default language has no prefix in addresses (/about, /uk/about); prefixed: every language has one (/en/about, /uk/about)"`
	}
}

type putURLModeIn struct {
	Site int64 `path:"site"`
	Body struct {
		URLMode string `json:"urlMode" enum:"unprefixed,prefixed" doc:"The new mode; no redirects are written, the old addresses are forwarded"`
	}
}

type addLocaleIn struct {
	Site int64 `path:"site"`
	Body struct {
		Code string `json:"code" minLength:"1" maxLength:"16" doc:"Short language code, like uk"`
	}
}

type putLocaleIn struct {
	Site int64  `path:"site"`
	Code string `path:"code"`
	Body struct {
		Hidden bool `json:"hidden"`
	}
}

// createSite runs the app's checks (Deps.CreateSite), else stores the site as is.
func (d Deps) createSite(ctx context.Context, in site.CreateInput) (site.Site, error) {
	if d.CreateSite != nil {
		return d.CreateSite(ctx, in)
	}
	return d.Sites.Create(ctx, in)
}

// addLocale runs the app's locale guards (Deps.AddLocale), else stores the language as is.
func (d Deps) addLocale(ctx context.Context, siteID int64, code string) error {
	if d.AddLocale != nil {
		return d.AddLocale(ctx, siteID, code)
	}
	return d.Sites.AddLocale(ctx, siteID, code)
}

// lastPublished is the newest publication of any entry of the site, in any of its languages.
func lastPublished(ctx context.Context, d Deps, s site.Site) (*time.Time, error) {
	var last *time.Time
	for _, def := range d.collections() {
		for _, l := range s.Locales {
			rows, err := def.Impl.List(ctx, s.ID, l.Code)
			if err != nil {
				return nil, err
			}
			for _, e := range rows {
				if p := e.LastPublishedAt; p != nil && (last == nil || p.After(*last)) {
					last = p
				}
			}
		}
	}
	return last, nil
}

// documents counts the entries of the site in locale, of every type ("missing" rows are not entries).
func documents(ctx context.Context, d Deps, siteID int64, locale string) (int, error) {
	n := 0
	for _, def := range d.collections() {
		rows, err := def.Impl.List(ctx, siteID, locale)
		if err != nil {
			return 0, err
		}
		for _, e := range rows {
			if e.ID != "" && e.Status != "missing" {
				n++
			}
		}
	}
	return n, nil
}

func buildSiteOut(ctx context.Context, d Deps, s site.Site) (SiteOut, error) {
	out := SiteOut{ID: s.ID, Name: s.Name, Host: s.PrimaryHost, DefaultLocale: s.DefaultLocale, Theme: s.Theme, URLMode: string(s.URLMode),
		Locales: make([]SiteLocaleOut, len(s.Locales))}
	for i, l := range s.Locales {
		out.Locales[i] = SiteLocaleOut{Code: l.Code, Hidden: l.Hidden}
	}
	last, err := lastPublished(ctx, d, s)
	if err != nil {
		return SiteOut{}, err
	}
	out.LastPublishedAt = stamp(last)
	return out, nil
}

// localesOf lists the languages of the site with their entry counts.
func localesOf(ctx context.Context, d Deps, siteID int64) (*localesOut, error) {
	s, err := d.Sites.ByID(ctx, siteID)
	if err != nil {
		return nil, fail(ctx, "site", err)
	}
	out := &localesOut{Body: make([]LocaleOut, len(s.Locales))}
	for i, l := range s.Locales {
		n, err := documents(ctx, d, s.ID, l.Code)
		if err != nil {
			return nil, fail(ctx, "count documents", err)
		}
		out.Body[i] = LocaleOut{Code: l.Code, Default: l.Code == s.DefaultLocale, Hidden: l.Hidden, Documents: n}
	}
	return out, nil
}

// visibleSites are the sites u may open: every site for an owner, else those they hold a role on; with an access
// token, only those it reaches.
func visibleSites(ctx context.Context, d Deps, u auth.User) ([]site.Site, error) {
	all, err := d.Sites.List(ctx)
	if err != nil {
		return nil, err
	}
	var roles map[int64]int64
	if !u.IsOwner {
		if roles, err = d.Auth.UserSiteRoles(ctx, u.ID); err != nil {
			return nil, err
		}
	}
	out := []site.Site{}
	for _, s := range all {
		if _, ok := roles[s.ID]; (ok || u.IsOwner) && tokenReaches(ctx, s.ID) {
			out = append(out, s)
		}
	}
	return out, nil
}

func registerSitesOps(api huma.API, d Deps) {
	tags := []string{"sites"}
	Register(api, Access{Token: TokenAllowed}, huma.Operation{
		OperationID: "sites-list", Method: http.MethodGet, Path: "/sites", Tags: tags,
		Summary: "The sites the user may open, with their languages and last publication",
	}, func(ctx context.Context, _ *struct{}) (*sitesListOut, error) {
		u, _ := UserFrom(ctx)
		sites, err := visibleSites(ctx, d, u)
		if err != nil {
			return nil, fail(ctx, "list sites", err)
		}
		out := &sitesListOut{Body: make([]SiteOut, len(sites))}
		for i, s := range sites {
			if out.Body[i], err = buildSiteOut(ctx, d, s); err != nil {
				return nil, fail(ctx, "last publication", err)
			}
		}
		return out, nil
	})

	Register(api, Access{Owner: true}, huma.Operation{
		OperationID: "sites-create", Method: http.MethodPost, Path: "/sites", Tags: tags,
		Summary:       "Create a site with its host, default language and theme; it answers at once",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createSiteIn) (*siteOneOut, error) {
		b := in.Body
		s, err := d.createSite(ctx, site.CreateInput{Name: b.Name, Host: b.Host, DefaultLocale: b.DefaultLocale, Theme: b.Theme,
			URLMode: site.URLMode(b.URLMode)})
		if err != nil {
			at, msg := "", err.Error()
			switch {
			case errors.Is(err, site.ErrHostTaken):
				at, msg = "/host", "This address is taken. Pick another." // New site form's words, shown at the field
			case errors.Is(err, site.ErrInvalidHost), errors.Is(err, site.ErrAdminHost):
				at = "/host"
			case errors.Is(err, site.ErrUnknownTheme):
				at = "/theme"
			case errors.Is(err, site.ErrInvalidLocale):
				at = "/defaultLocale"
			case errors.Is(err, site.ErrInvalidURLMode):
				at = "/urlMode"
			default:
				return nil, fail(ctx, "create site", err)
			}
			return nil, problem(http.StatusUnprocessableEntity, "invalid_site", "the site cannot be created", fieldErr(at, msg))
		}
		d.Events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: s.ID})
		o, err := buildSiteOut(ctx, d, s)
		if err != nil {
			return nil, fail(ctx, "site", err)
		}
		return &siteOneOut{Body: o}, nil
	})

	Register(api, Access{Owner: true, Token: TokenAllowed}, huma.Operation{
		OperationID: "themes-list", Method: http.MethodGet, Path: "/themes", Tags: tags,
		Summary: "The installed themes, for a new site",
	}, func(ctx context.Context, _ *struct{}) (*themesOut, error) {
		out := &themesOut{Body: []ThemeOut{}}
		if d.Themes != nil {
			for _, t := range d.Themes() {
				out.Body = append(out.Body, ThemeOut{ID: t.ID, Name: t.Name, Version: t.Version, Description: t.Description,
					MissingModules: []string{}})
			}
		}
		return out, nil
	})

	langTags := []string{"languages"}
	Register(api, Access{SitePerm: settings.PermSettings, Token: TokenAllowed}, huma.Operation{
		OperationID: "locales-list", Method: http.MethodGet, Path: "/sites/{site}/locales", Tags: langTags,
		Summary: "The languages of the site, in order, with their entry counts",
	}, func(ctx context.Context, _ *siteParam) (*localesOut, error) {
		st, _ := SiteFrom(ctx)
		return localesOf(ctx, d, st.ID)
	})

	Register(api, Access{SitePerm: settings.PermSettings, Token: TokenSettings}, huma.Operation{
		OperationID: "locales-add", Method: http.MethodPost, Path: "/sites/{site}/locales", Tags: langTags,
		Summary:       "Add a language at the end; nothing is created or published in it",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *addLocaleIn) (*localesOut, error) {
		st, _ := SiteFrom(ctx)
		if err := d.addLocale(ctx, st.ID, in.Body.Code); err != nil {
			switch {
			case errors.Is(err, site.ErrNotFound):
				return nil, problem(http.StatusNotFound, "not_found", "site not found")
			case errors.Is(err, site.ErrInvalidLocale), errors.Is(err, site.ErrLocaleExists), errors.Is(err, site.ErrLocaleRefused):
				// A module's refusal (a page at /<code>) names the code too.
				return nil, problem(http.StatusUnprocessableEntity, "invalid_locale", "the language cannot be added", fieldErr("/code", err.Error()))
			}
			return nil, fail(ctx, "add locale", err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: st.ID})
		return localesOf(ctx, d, st.ID)
	})

	Register(api, Access{SitePerm: settings.PermSettings, Token: TokenSettings}, huma.Operation{
		OperationID: "locales-put", Method: http.MethodPut, Path: "/sites/{site}/locales/{code}", Tags: langTags,
		Summary: "Hide a language (its pages answer 404) or show it again; the default language stays shown",
	}, func(ctx context.Context, in *putLocaleIn) (*localesOut, error) {
		st, _ := SiteFrom(ctx)
		if !st.HasLocale(in.Code) {
			return nil, problem(http.StatusNotFound, "not_found", "the site has no such language")
		}
		if in.Body.Hidden && in.Code == st.DefaultLocale {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_locale", "the default language cannot be hidden",
				fieldErr("/hidden", "the default language cannot be hidden"))
		}
		if err := d.Sites.SetLocaleHidden(ctx, st.ID, in.Code, in.Body.Hidden); err != nil {
			if errors.Is(err, site.ErrNoLocale) {
				return nil, problem(http.StatusNotFound, "not_found", "the site has no such language")
			}
			return nil, fail(ctx, "set locale hidden", err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: st.ID})
		return localesOf(ctx, d, st.ID)
	})

	Register(api, Access{SitePerm: settings.PermSettings, Token: TokenSettings}, huma.Operation{
		OperationID: "sites-url-mode", Method: http.MethodPut, Path: "/sites/{site}/url-mode", Tags: langTags,
		Summary: "Switch the site between unprefixed and prefixed addresses; no redirects are written, the old addresses are forwarded",
	}, func(ctx context.Context, in *putURLModeIn) (*siteOneOut, error) {
		st, _ := SiteFrom(ctx)
		if err := d.Sites.SetURLMode(ctx, st.ID, site.URLMode(in.Body.URLMode)); err != nil {
			switch {
			case errors.Is(err, site.ErrNotFound):
				return nil, problem(http.StatusNotFound, "not_found", "site not found")
			case errors.Is(err, site.ErrInvalidURLMode):
				return nil, problem(http.StatusUnprocessableEntity, "invalid_url_mode", "the URL mode cannot be set", fieldErr("/urlMode", err.Error()))
			}
			return nil, fail(ctx, "set url mode", err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: st.ID})
		cur, err := d.Sites.ByID(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "site", err)
		}
		o, err := buildSiteOut(ctx, d, cur)
		if err != nil {
			return nil, fail(ctx, "site", err)
		}
		return &siteOneOut{Body: o}, nil
	})
}
