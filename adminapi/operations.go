package adminapi

import "github.com/danielgtaylor/huma/v2"

// Operation is an operation of the admin API as a caller in process sees it (the MCP server).
type Operation struct {
	ID, Method string
	Path       string   // below /api/v1, with its {parameters}
	Module     string   // the module that registered it; "" for the core's
	Token      TokenUse // whether an access token may call it
	PathParams []string
	Query      []string // its query parameters
}

// Operations lists the operations of the API document o by id.
func Operations(o *huma.OpenAPI) map[string]Operation {
	out := map[string]Operation{}
	for _, item := range o.Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op == nil {
				continue
			}
			acc, _ := op.Metadata[accessKey].(Access)
			owner, _ := op.Metadata[ownerKey].(string)
			x := Operation{ID: op.OperationID, Method: op.Method, Path: op.Path, Module: owner, Token: acc.Token}
			for _, p := range op.Parameters {
				switch p.In {
				case "path":
					x.PathParams = append(x.PathParams, p.Name)
				case "query":
					x.Query = append(x.Query, p.Name)
				}
			}
			out[x.ID] = x
		}
	}
	return out
}
