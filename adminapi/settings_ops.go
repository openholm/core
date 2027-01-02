package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/settings"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// SettingsGroupOut is a settings group the user may edit, with its schema and current value.
type SettingsGroupOut struct {
	ID     string          `json:"id"`
	Label  string          `json:"label"`
	Scope  string          `json:"scope" enum:"site,installation" doc:"An installation group has one value for every site"`
	Schema json.RawMessage `json:"schema" doc:"JSON Schema of the value; titles and descriptions are the field labels"`
	Value  json.RawMessage `json:"value" doc:"Saved value over the schema's defaults"`
}

type settingsListOut struct{ Body []SettingsGroupOut }
type settingsGroupOut struct{ Body SettingsGroupOut }

type putSettingsIn struct {
	Site  int64  `path:"site"`
	Group string `path:"group"`
	Body  json.RawMessage
}

// canEditSettings says whether u may edit the group on the site.
func canEditSettings(ctx context.Context, d Deps, u auth.User, siteID int64, g module.SettingsGroup) (bool, error) {
	// An installation group changes every site, so only owners edit it, whatever its Perm.
	if ownerOnly(g) {
		return u.IsOwner, nil
	}
	return userCan(ctx, d, u, siteID, g.Perm)
}

// ownerOnly says whether only owners edit the group: its own flag, or a value that changes every site.
func ownerOnly(g module.SettingsGroup) bool { return g.Owner || g.Scope == module.ScopeInstallation }

// tokenBarred says whether the call comes through an access token and the group is owner-only: tokens never read or
// save those, whoever owns the token.
func tokenBarred(ctx context.Context, g module.SettingsGroup) bool {
	_, viaToken := TokenFrom(ctx)
	return viaToken && ownerOnly(g)
}

// tokenSettingsGuard keeps a token from changing notification destinations in settings: contact.email (copied into
// new forms' recipients) and general.telegramChatId (where ready-to-publish notices go). An omitted or equal (after
// trim) value keeps the stored one; a different one is 403 token_forbidden. Session callers and other groups pass
// untouched.
func tokenSettingsGuard(ctx context.Context, d Deps, siteID int64, g module.SettingsGroup, body json.RawMessage) (json.RawMessage, error) {
	if _, viaToken := TokenFrom(ctx); !viaToken {
		return body, nil
	}
	var field, label string
	switch g.ID {
	case settings.ContactID:
		field, label = "email", "contact.email"
	case settings.GeneralGroup:
		field, label = "telegramChatId", "general.telegramChatId"
	default:
		return body, nil
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(body, &in) != nil || in == nil {
		return body, nil // not an object: the schema refuses it
	}
	stored, err := d.Settings.Get(ctx, siteID, g.ID)
	if err != nil {
		return nil, fail(ctx, "get settings", err)
	}
	var curMap map[string]json.RawMessage
	if err := json.Unmarshal(stored, &curMap); err != nil {
		return nil, fail(ctx, "get settings", err)
	}
	var curVal string
	if raw, ok := curMap[field]; ok {
		if err := json.Unmarshal(raw, &curVal); err != nil {
			return nil, fail(ctx, "get settings", err)
		}
	}
	if raw, ok := in[field]; ok {
		var next string
		if json.Unmarshal(raw, &next) != nil {
			return body, nil // not a string: the schema refuses it
		}
		if strings.TrimSpace(next) != strings.TrimSpace(curVal) {
			return nil, problem(http.StatusForbidden, "token_forbidden", label+" can only be changed in the admin")
		}
	}
	keep, err := json.Marshal(curVal)
	if err != nil {
		return nil, fail(ctx, "get settings", err)
	}
	in[field] = keep
	out, err := json.Marshal(in)
	if err != nil {
		return nil, fail(ctx, "get settings", err)
	}
	return out, nil
}

func settingsGroupBody(ctx context.Context, d Deps, siteID int64, g module.SettingsGroup) (SettingsGroupOut, error) {
	v, err := d.Settings.Get(ctx, siteID, g.ID)
	if err != nil {
		return SettingsGroupOut{}, err
	}
	scope := g.Scope
	if scope == "" {
		scope = module.ScopeSite
	}
	return SettingsGroupOut{ID: g.ID, Label: g.Label, Scope: scope, Schema: g.Schema, Value: v}, nil
}

// settingsForeign refuses a value naming a file of another site (a ValidationError at the file's id).
func settingsForeign(ctx context.Context, d Deps, siteID int64, g module.SettingsGroup, v json.RawMessage) error {
	if d.Media == nil {
		return nil
	}
	return foreignErr(d.Media.Foreign(ctx, siteID, media.ValueRefs(g.Schema, v, "")))
}

func registerSettingsOps(api huma.API, d Deps) {
	Register(api, Access{SiteMember: true, Token: TokenSettings}, huma.Operation{
		OperationID: "settings-list", Method: http.MethodGet, Path: "/sites/{site}/settings", Tags: []string{"settings"},
		Summary: "The settings groups the user may edit on the site, with schemas and values; a module's groups only while " +
			"it is on there. Theme settings are not listed: theme-get carries the active theme's",
	}, func(ctx context.Context, _ *siteParam) (*settingsListOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		out := &settingsListOut{Body: []SettingsGroupOut{}}
		for _, g := range d.Settings.Groups() {
			if g.ID == theme.SettingsKey || theme.IsSettingsGroup(g.ID) {
				continue // edited in the Theme section
			}
			if tokenBarred(ctx, g) {
				continue
			}
			ok, err := canEditSettings(ctx, d, u, st.ID, g)
			if err == nil && ok {
				ok, err = d.moduleOn(ctx, st.ID, OwnedSettings, g.ID)
			}
			if err != nil {
				return nil, fail(ctx, "can", err)
			}
			if !ok {
				continue
			}
			b, err := settingsGroupBody(ctx, d, st.ID, g)
			if err != nil {
				return nil, fail(ctx, "get settings", err)
			}
			out.Body = append(out.Body, b)
		}
		return out, nil
	})

	Register(api, Access{SiteMember: true, Token: TokenSettings}, huma.Operation{
		OperationID: "settings-put", Method: http.MethodPut, Path: "/sites/{site}/settings/{group}", Tags: []string{"settings"},
		Summary: "Save a settings group; it goes live at once (no drafts)",
	}, func(ctx context.Context, in *putSettingsIn) (*settingsGroupOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		g, ok := d.Settings.Group(in.Group)
		if !ok {
			return nil, problem(http.StatusNotFound, "not_found", "no such settings group")
		}
		if tokenBarred(ctx, g) {
			return nil, problem(http.StatusForbidden, "token_forbidden", "owner-only settings are not open to tokens")
		}
		can, err := canEditSettings(ctx, d, u, st.ID, g)
		if err != nil {
			return nil, fail(ctx, "can", err)
		}
		if !can {
			return nil, problem(http.StatusForbidden, "forbidden", "not allowed")
		}
		if on, err := d.moduleOn(ctx, st.ID, OwnedSettings, g.ID); err != nil {
			return nil, fail(ctx, "module switch", err)
		} else if !on {
			return nil, moduleOff()
		}
		body, err := tokenSettingsGuard(ctx, d, st.ID, g, in.Body)
		if err != nil {
			return nil, err
		}
		err = settingsForeign(ctx, d, st.ID, g, body)
		if err == nil {
			err = d.Settings.Put(ctx, st.ID, g.ID, body, u.ID)
		}
		if err != nil {
			var vv module.ValidationError
			switch {
			case errors.As(err, &vv):
				errs := make([]error, len(vv.Errors))
				for i, f := range vv.Errors {
					errs[i] = fieldErr(f.Pointer, f.Message)
				}
				return nil, problem(http.StatusUnprocessableEntity, "invalid_settings", "the settings are not valid", errs...)
			case errors.Is(err, site.ErrNotFound):
				return nil, problem(http.StatusNotFound, "not_found", "site not found")
			case errors.Is(err, settings.ErrUnknownGroup):
				return nil, problem(http.StatusNotFound, "not_found", "no such settings group")
			}
			return nil, fail(ctx, "put settings", err)
		}
		ev := events.Event{Name: events.SettingsChanged, SiteID: st.ID, Group: g.ID}
		if g.Scope == module.ScopeInstallation {
			ev.SiteID = 0
		}
		d.Events.Publish(ctx, ev)
		b, err := settingsGroupBody(ctx, d, st.ID, g)
		if err != nil {
			return nil, fail(ctx, "get settings", err)
		}
		return &settingsGroupOut{Body: b}, nil
	})
}
