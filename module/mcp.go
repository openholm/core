package module

import "encoding/json"

// MCPTool is a tool of the MCP server at admin.<domain>/mcp (Registrar.MCPTool): an agent calls it with a personal
// access token and it runs one of the module's admin API operations, through the same checks as the admin.
type MCPTool struct {
	// Name is "<module>_<tool>": lower-case letters, digits and _ ("forms_list_submissions").
	Name string
	// Description tells an agent what the tool does, when to use it and its pitfalls, in one paragraph.
	Description string
	// Op is the id of the operation the tool runs: one the module registered through adminapi.Register with a token
	// class other than adminapi.TokenNever.
	Op string
	// Input is the JSON Schema of the arguments, of type object; nil takes any object. An argument named like a path
	// parameter of the operation fills the path, one named like a query parameter the query; the rest go to the
	// query of a GET and into the JSON body of any other method.
	Input json.RawMessage
}
