package module

import "context"

// Person is an account as a module sees it.
type Person struct {
	ID       int64
	Name     string
	Email    string
	Disabled bool
}

// Member is a person who holds a permission on a site, with the languages they are limited to there.
type Member struct {
	Person
	Locales []string // nil: all languages
	Role    string   // the role's name on the site; "Owner" for an owner, whatever their role row says
}

// People is the core's read-only lookup of the accounts and their access to a site (Registrar.People).
type People interface {
	// Person returns the account; ok is false for an unknown id.
	Person(ctx context.Context, id int64) (Person, bool, error)
	// Members lists, by id, the people who hold perm on the site (owners included, enabled or not), each with their
	// language limit (nil = all).
	Members(ctx context.Context, siteID int64, perm string) ([]Member, error)
	// Locales is the languages the person is limited to on the site; nil for all of them, and for an owner and for
	// someone without a role there.
	Locales(ctx context.Context, userID, siteID int64) ([]string, error)
	// Can reports whether the person holds perm on the site, as the core's Authorizer decides; false for an unknown
	// id.
	Can(ctx context.Context, userID, siteID int64, perm string) (bool, error)
}
