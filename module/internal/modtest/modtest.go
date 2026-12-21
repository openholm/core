// Package modtest holds a stub module for tests that need a module type from another package.
package modtest

import "openholm.com/core/module"

// Stub is a module with a fixed Info.
type Stub struct{ I module.Info }

func (s *Stub) Info() module.Info               { return s.I }
func (s *Stub) Register(module.Registrar) error { return nil }
