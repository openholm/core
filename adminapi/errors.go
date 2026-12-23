package adminapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/module"
)

// Problem is the one error shape of the API: RFC 9457 problem details plus a stable
// machine-readable code. Field errors carry JSON pointers in errors[].location.
type Problem struct {
	huma.ErrorModel
	Code string `json:"code,omitempty" doc:"Stable error code, e.g. bad_credentials"`
	// Set on a 409 from an editable entry: who wrote it last and when.
	UpdatedByName string `json:"updatedByName,omitempty" doc:"409 on an entry: the person who changed it; empty when unknown"`
	UpdatedAt     string `json:"updatedAt,omitempty" doc:"409 on an entry: when it was changed, UTC, 2006-01-02T15:04:05Z"`
	// Set on a 409 "duplicate" from an upload: the site's file with the same bytes.
	Existing *MediaItem `json:"existing,omitempty" doc:"409 duplicate on an upload: the file already in the library"`
	// Set on a 409 "in_use" from a file delete: where the file is used.
	Uses []MediaUse `json:"uses,omitempty" doc:"409 in_use on a file delete: where the file is used"`
	// Set on a 409 "in_use" from an entry's trash: the entries that use its document.
	Pages []DocUseOut `json:"pages,omitempty" doc:"409 in_use on an entry delete: the entries that use its document"`
	// Set on a 409 "module_locked": what needs the module on the site.
	LockedBy *ModuleLock `json:"lockedBy,omitempty" doc:"409 module_locked: the theme or the module that needs it"`
	// Set on a 422 "modules_off" or "modules_not_needed" from a theme switch.
	Modules []string `json:"modules,omitempty" doc:"422 modules_off: the modules the theme needs that are still off; 422 modules_not_needed: the listed modules it does not need switched on"`
}

// codeErr carries an error code through huma.WriteErr / NewError.
type codeErr string

func (c codeErr) Error() string { return string(c) }

func init() {
	huma.NewError = newProblem
}

// newProblem replaces huma's error constructor, which only huma's own paths and
// huma.Error4xx helpers reach: request-schema violations come as 422 and become 400
// with code "validation". The package's own errors go through problem(), which keeps
// the status as given (domain field errors answer 422).
func newProblem(status int, msg string, errs ...error) huma.StatusError {
	if status == http.StatusUnprocessableEntity {
		return buildProblem(http.StatusBadRequest, msg, append([]error{codeErr("validation")}, errs...)...)
	}
	return buildProblem(status, msg, errs...)
}

// buildProblem makes the answer: adds the code, rewrites "body.a[0].b" locations into
// JSON pointers and never echoes submitted values (passwords).
func buildProblem(status int, msg string, errs ...error) huma.StatusError {
	p := &Problem{}
	p.Status, p.Title, p.Detail = status, http.StatusText(status), msg
	for _, e := range errs {
		switch e := e.(type) {
		case nil:
		case codeErr:
			p.Code = string(e)
		case conflictInfo:
			p.UpdatedByName, p.UpdatedAt = e.name, e.at
		case duplicateInfo:
			p.Existing = e.item
		case usesInfo:
			p.Uses = e.uses
		case pagesInfo:
			p.Pages = make([]DocUseOut, len(e))
			for i, u := range e {
				p.Pages[i] = DocUseOut{Type: u.Type, Doc: u.Doc, ID: u.Entry, Locale: u.Locale, Title: u.Title, Draft: u.Draft, Live: u.Live}
			}
		case lockedInfo:
			p.LockedBy = &e.by
		case modulesOffInfo:
			p.Modules = e.modules
		case huma.ErrorDetailer:
			d := *e.ErrorDetail()
			d.Value = nil
			d.Location = pointer(d.Location)
			p.Errors = append(p.Errors, &d)
		default:
			p.Errors = append(p.Errors, &huma.ErrorDetail{Message: e.Error()})
		}
	}
	return p
}

// pointer turns huma's "body.items[3].tags" into "/items/3/tags"; other locations
// (path, query, header) and ready pointers stay as they are.
func pointer(loc string) string {
	rest, ok := strings.CutPrefix(loc, "body")
	if !ok || (rest != "" && rest[0] != '.' && rest[0] != '[') {
		return loc
	}
	var b strings.Builder
	for _, r := range rest {
		switch r {
		case '.', '[':
			b.WriteByte('/')
		case ']':
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// problem builds an error answer with a code; errs may hold field errors.
func problem(status int, code, msg string, errs ...error) error {
	return buildProblem(status, msg, append([]error{codeErr(code)}, errs...)...)
}

// fieldErr is a field error at a JSON pointer such as "/password".
func fieldErr(ptr, msg string) error {
	return &huma.ErrorDetail{Location: ptr, Message: msg}
}

// internal logs nothing itself; it is the answer for an unexpected failure.
func internal() error {
	return problem(http.StatusInternalServerError, "internal", "internal error")
}

// Error is the answer of a module operation that refuses a call: status, a stable code, a message and
// field errors at JSON pointers into the request body ("/from").
func Error(status int, code, msg string, fields ...module.FieldError) error {
	errs := make([]error, len(fields))
	for i, f := range fields {
		errs[i] = fieldErr(f.Pointer, f.Message)
	}
	return problem(status, code, msg, errs...)
}

// Internal logs err with what and answers 500, for a module operation's unexpected failure.
func Internal(ctx context.Context, what string, err error) error { return fail(ctx, what, err) }
