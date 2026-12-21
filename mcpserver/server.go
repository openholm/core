// Package mcpserver is the MCP server at admin.<domain>/mcp: an agent calls it with a personal access
// token, and every tool runs an admin API operation in process through the same handler as the admin.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/version"
)

// Deps are what the server runs on.
type Deps struct {
	API     http.Handler         // the admin API (adminapi.New), answering under /api/v1
	OpenAPI func() *huma.OpenAPI // its document: operation ids, methods and paths
	Auth    *auth.Store
	// Throttle is the API's TokenThrottle: a wrong token here slows the address there too.
	Throttle *auth.Throttle
	// AdminOrigin is the admin host's origin ("https://admin.example.com"), for upload_media_command.
	AdminOrigin string
	// Modules are the modules' tools (Registrar.MCPTool), checked at start; ModuleOn says whether a module is on for a
	// site (nil: on everywhere).
	Modules  []module.MCPTool
	ModuleOn func(ctx context.Context, siteID int64, module string) (bool, error)
}

// IsCoreTool reports whether name is a tool of the core, which a module cannot take.
func IsCoreTool(name string) bool {
	for _, t := range coreTools {
		if t.name == name {
			return true
		}
	}
	return false
}

// maxBody caps a /mcp request body; a larger one is refused with 413 before the SDK parses it.
const maxBody = 4 << 20

type handler struct {
	d    Deps
	disp *dispatcher
	mods []tool // the modules' tools, in registration order
	mcp  *mcp.StreamableHTTPHandler
}

type serverKey struct{}

// New returns the handler of /mcp: the bearer token is checked like the API's guard checks it, then the SDK's
// streamable HTTP transport, stateless, serves a server made for the call with the tools its token may use.
func New(d Deps) http.Handler {
	h := &handler{d: d, disp: newDispatcher(d.API, d.OpenAPI())}
	for _, t := range d.Modules {
		input := string(t.Input)
		if len(t.Input) == 0 {
			input = `{"type": "object"}`
		}
		op := h.disp.ops[t.Op]
		// A tool on a publishing operation is listed only for a token that may publish, like the core's publish; one on
		// a settings operation only for a token with the settings grant.
		h.mods = append(h.mods, tool{name: t.Name, desc: t.Description, input: input, module: op.Module,
			publish: op.Token == adminapi.TokenPublish, settings: op.Token == adminapi.TokenSettings,
			hint: genericHint, run: passthrough(t.Op)})
	}
	h.mcp = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		s, _ := r.Context().Value(serverKey{}).(*mcp.Server)
		return s
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// Agents send a bearer token, which a browser never adds on its own, so DNS rebinding gains nothing; the check
		// would refuse a dev admin host like admin.site.localhost.
		DisableLocalhostProtection: true,
	})
	return h
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ip := adminapi.ClientIP(r)
	authz := r.Header.Get("Authorization")
	_, tok, err := adminapi.VerifyBearer(r.Context(), h.d.Auth, h.d.Throttle, ip, authz)
	if errors.Is(err, auth.ErrInvalidToken) {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		adminapi.WriteProblem(w, http.StatusUnauthorized, "invalid_token", adminapi.MsgInvalidToken)
		return
	}
	if errors.Is(err, adminapi.ErrThrottleUnavailable) {
		slog.ErrorContext(r.Context(), "mcp: access token", "err", err)
		adminapi.WriteProblem(w, http.StatusServiceUnavailable, "unavailable", adminapi.MsgUnavailable)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "mcp: access token", "err", err)
		adminapi.WriteProblem(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	if h.d.Auth.TouchDue(tok) {
		if err := h.d.Auth.TouchAccessToken(r.Context(), tok.ID, ip); err != nil {
			slog.ErrorContext(r.Context(), "mcp: touch token", "err", err)
		}
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	}
	c := caller{authz: authz, ip: ip, ua: r.UserAgent(), token: tok}
	s := h.server(r.Context(), c)
	h.mcp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), serverKey{}, s)))
}

// server is the MCP server of one call, with the tools c's token may use.
func (h *handler) server(ctx context.Context, c caller) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "openholm", Version: version.Version}, &mcp.ServerOptions{Instructions: instructionsFor(c)})
	e := env{d: h.disp, c: c, origin: h.d.AdminOrigin}
	for _, t := range h.tools(ctx, c) {
		s.AddTool(&mcp.Tool{Name: t.name, Description: t.desc, InputSchema: json.RawMessage(t.input)}, t.handler(e))
	}
	return s
}

// tools lists the tools of c's token: publishing ones (the core's and modules' tools on TokenPublish operations) only
// when it may publish, settings ones (TokenSettings operations) only with the settings grant, a module's tool only
// when the module is on for a site it reaches.
func (h *handler) tools(ctx context.Context, c caller) []tool {
	var out []tool
	for _, t := range coreTools {
		if t.listedFor(c) {
			out = append(out, t)
		}
	}
	if len(h.mods) == 0 {
		return out
	}
	sites := h.sites(ctx, c)
	on := map[string]bool{}
	for _, t := range h.mods {
		if !t.listedFor(c) {
			continue
		}
		if _, known := on[t.module]; !known {
			on[t.module] = h.onSomewhere(ctx, sites, t.module)
		}
		if on[t.module] {
			out = append(out, t)
		}
	}
	return out
}

// listedFor says whether c's token may be offered t: a publishing tool needs MayPublish, a settings tool MaySettings.
func (t tool) listedFor(c caller) bool {
	return (!t.publish || c.token.MayPublish) && (!t.settings || c.token.MaySettings)
}

// sites are the ids of the sites c's token reaches, as me-get lists them; none when it fails.
func (h *handler) sites(ctx context.Context, c caller) []int64 {
	status, body, err := h.disp.call(ctx, c, "me-get", nil)
	var me adminapi.Me
	if err == nil && status == http.StatusOK {
		err = json.Unmarshal(body, &me)
	} else if err == nil {
		err = errors.New(problemText(status, body, ""))
	}
	if err != nil {
		slog.ErrorContext(ctx, "mcp: sites of the token", "err", err)
		return nil
	}
	ids := make([]int64, len(me.Sites))
	for i, s := range me.Sites {
		ids[i] = s.ID
	}
	return ids
}

// onSomewhere reports whether the module name is on for one of sites.
func (h *handler) onSomewhere(ctx context.Context, sites []int64, name string) bool {
	if h.d.ModuleOn == nil {
		return len(sites) > 0
	}
	for _, id := range sites {
		on, err := h.d.ModuleOn(ctx, id, name)
		if err != nil {
			slog.ErrorContext(ctx, "mcp: module switch", "module", name, "err", err)
			continue
		}
		if on {
			return true
		}
	}
	return false
}

// handler runs t with e, its arguments decoded as an object.
func (t tool) handler(e env) mcp.ToolHandler {
	e.hint = t.hint
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := map[string]json.RawMessage{}
		if raw := req.Params.Arguments; len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &args); err != nil {
				return failed("invalid_arguments: the arguments must be a JSON object"), nil
			}
		}
		return t.run(ctx, &e, args), nil
	}
}
