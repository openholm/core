package module

import "encoding/json"

// Described is a module that carries its ai.md, embedded with //go:embed.
type Described interface{ AIDoc() []byte }

// Provided is a thing a module defines through another module.
type Provided struct {
	Kind   string // "block" | "content-type"
	Name   string // block type or content type name
	Label  string
	Owner  string // the module that defined it
	Schema json.RawMessage
}

// Provider is a module that holds definitions made by other modules (blocks, content).
type Provider interface{ Provided() []Provided }
