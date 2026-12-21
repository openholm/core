package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
)

// basePath is where the admin API answers; operation paths are below it.
const basePath = "/api/v1"

// caller is who called /mcp: the Authorization header every operation gets again, the address and user agent the
// guard sees, and the token.
type caller struct {
	authz, ip, ua string
	token         auth.AccessToken
}

// dispatcher runs admin API operations in process: a call is a request served by the API handler, so the guard,
// the token's rights, validation, version checks, events and history are the admin's own.
type dispatcher struct {
	api http.Handler
	ops map[string]adminapi.Operation
}

func newDispatcher(api http.Handler, doc *huma.OpenAPI) *dispatcher {
	return &dispatcher{api: api, ops: adminapi.Operations(doc)}
}

// call runs the operation id for c with args: an argument named like a path parameter fills the path, one named like
// a query parameter the query; the rest go to the query of a GET and into the JSON body of any other method. status
// and body are the operation's answer; err is an argument it cannot take.
func (d *dispatcher) call(ctx context.Context, c caller, id string, args map[string]json.RawMessage) (int, []byte, error) {
	return d.callBody(ctx, c, id, args, nil)
}

// callBody is call with the JSON body given as is: for an operation whose body is one value of the tool's arguments,
// not the rest of them. A nil body is the rest of the arguments, as call has it.
func (d *dispatcher) callBody(ctx context.Context, c caller, id string, args map[string]json.RawMessage, jsonBody json.RawMessage) (int, []byte, error) {
	op, ok := d.ops[id]
	if !ok {
		return 0, nil, fmt.Errorf("unknown operation %q", id)
	}
	rest := maps.Clone(args)
	if rest == nil {
		rest = map[string]json.RawMessage{}
	}
	path := op.Path
	for _, name := range op.PathParams {
		v, ok, err := scalar(rest[name])
		if err != nil {
			return 0, nil, fmt.Errorf("argument %q: %w", name, err)
		}
		if !ok {
			return 0, nil, fmt.Errorf("missing argument %q", name)
		}
		path = strings.Replace(path, "{"+name+"}", url.PathEscape(v), 1)
		delete(rest, name)
	}
	q := url.Values{}
	addQuery := func(name string) error {
		v, ok, err := scalar(rest[name])
		if err != nil {
			return fmt.Errorf("argument %q: %w", name, err)
		}
		if ok {
			q.Set(name, v)
		}
		delete(rest, name)
		return nil
	}
	for _, name := range op.Query {
		if _, ok := rest[name]; ok {
			if err := addQuery(name); err != nil {
				return 0, nil, err
			}
		}
	}
	var body io.Reader = http.NoBody // a server request always has one
	if op.Method == http.MethodGet {
		for name := range rest {
			if err := addQuery(name); err != nil {
				return 0, nil, err
			}
		}
	} else {
		b := []byte(jsonBody)
		if jsonBody == nil {
			var err error
			if b, err = json.Marshal(rest); err != nil {
				return 0, nil, err
			}
		}
		body = bytes.NewReader(b)
	}
	target := basePath + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	// The /mcp request's chi route would steer the API's router: chi reuses a route context it finds.
	ctx = context.WithValue(ctx, chi.RouteCtxKey, nil)
	req, err := http.NewRequestWithContext(ctx, op.Method, target, body)
	if err != nil {
		return 0, nil, err
	}
	req.RemoteAddr = c.ip
	req.Header.Set("Authorization", c.authz)
	req.Header.Set("X-Forwarded-For", c.ip)
	req.Header.Set("Content-Type", "application/json")
	if c.ua != "" {
		req.Header.Set("User-Agent", c.ua)
	}
	rec := &recorder{header: http.Header{}}
	d.api.ServeHTTP(rec, req)
	if rec.code == 0 {
		rec.code = http.StatusOK
	}
	return rec.code, rec.body.Bytes(), nil
}

// scalar is a path or query value: a string, number or boolean as text, a list of them joined by commas; ok is false
// for a missing or null argument.
func scalar(raw json.RawMessage) (string, bool, error) {
	if len(raw) == 0 {
		return "", false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false, err
	}
	switch v := v.(type) {
	case nil:
		return "", false, nil
	case string:
		return v, true, nil
	case json.Number:
		return v.String(), true, nil
	case bool:
		if v {
			return "true", true, nil
		}
		return "false", true, nil
	case []any:
		parts := make([]string, len(v))
		for i, x := range v {
			b, _ := json.Marshal(x)
			s, ok, err := scalar(b)
			if err != nil || !ok {
				return "", false, errors.New("a list must hold strings, numbers or booleans")
			}
			parts[i] = s
		}
		return strings.Join(parts, ","), true, nil
	}
	return "", false, errors.New("must be a string, a number or a boolean")
}

// recorder keeps the answer of an operation.
type recorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.body.Write(b)
}
