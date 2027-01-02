package module

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

var (
	// ErrEntryNotFound is returned when an entry does not exist on the site.
	ErrEntryNotFound = errors.New("entry not found")
	// ErrConflict is returned when the version sent does not match the stored entry.
	ErrConflict = errors.New("entry version mismatch")
	// ErrNotPublished is returned by Discard for an entry that is not live: there is no live copy to go back to.
	ErrNotPublished = errors.New("entry is not published")
	// ErrSourceChanged is returned by MarkUpToDate when the source's live version is not the one reviewed.
	ErrSourceChanged = errors.New("the source changed since it was reviewed")
)

// FieldError.Kind values used by modules to classify warnings for site audits without coupling the core to modules.
const (
	KindSEO        = "seo"
	KindBrokenLink = "broken_link"
)

// FieldError is one invalid input. Pointer is a JSON pointer into the request body,
// e.g. "/slug", "/fields/title", "/blocks/2/data/title".
type FieldError struct {
	Pointer, Message string
	// Advice marks a suggestion about a valid value (a long page title), not a schema error. Only Entry.Warnings holds
	// such ones.
	Advice bool
	// Kind classifies a warning for site audits (KindSEO, KindBrokenLink); empty uses the audit's default.
	Kind string
}

// ValidationError is the answer for input a collection refuses.
type ValidationError struct{ Errors []FieldError }

func (e ValidationError) Error() string {
	parts := make([]string, len(e.Errors))
	for i, f := range e.Errors {
		parts[i] = f.Pointer + ": " + f.Message
	}
	return "validation failed: " + strings.Join(parts, "; ")
}

// ConflictError is the answer for a write with a stale Version: who wrote the entry last
// and when. errors.Is(err, ErrConflict) is true for it.
type ConflictError struct {
	UpdatedBy *int64
	UpdatedAt time.Time
}

func (e ConflictError) Error() string        { return ErrConflict.Error() }
func (e ConflictError) Is(target error) bool { return target == ErrConflict }

// DocUse is one entry (one language row) that uses a document, as a refusal to trash that document lists it.
type DocUse struct {
	Type, Doc, Entry, Locale, Title string
	Draft, Live                     bool // the entry's draft uses it, its live copy does
}

// InUseError is a collection's refusal to move a document to the trash because other entries use it (a global block
// that pages show). Nothing is trashed.
type InUseError struct{ Uses []DocUse }

func (e InUseError) Error() string { return "the document is used" }

// LiveCopy is the published copy of an entry.
type LiveCopy struct {
	Slug           string
	Fields, Blocks json.RawMessage
}

// LangState is one language of a document, for the language chips of an entry.
type LangState struct {
	Locale, ID, Status string // Status: "draft" | "published" | "missing" (no entry in that language; ID is "")
	Changed, Outdated  bool
}

// Entry is one editable item of a collection. Slug, Fields and Blocks are the working
// draft; Live is what the site serves.
type Entry struct {
	ID                   string
	DocID                string // shared by the locales of one document
	SiteID               int64
	Locale, Slug, Status string          // Status: "draft" (not live) | "published" (live) | "missing" (List rows only)
	Title                string          // from the def's TitleField; the admin API fills it from Fields when empty
	Fields, Blocks       json.RawMessage // Blocks: [{"id":…,"type":…,"data":…,"anchor"?:…}]
	CreatedBy, UpdatedBy *int64
	UpdatedByToken       *int64 // the access token behind the last draft write; nil for a signed-in user
	CreatedAt, UpdatedAt time.Time
	PublishedAt          *time.Time // first publication
	LastPublishedAt      *time.Time
	Live                 *LiveCopy    // nil when not live
	Changed              bool         // live, and the draft differs from the live copy
	PublishedVersion     int          // version number live now; 0 when not live
	Issues               []FieldError // schema problems of the draft; Publish refuses while any
	Warnings             []FieldError // what publishing should know but does not stop it (a block of another theme, advice of other modules)
	Version              string       // opaque; equals UpdatedAt in the storage time format with nanoseconds

	// Translations. SourceLocale is the language this entry was translated from ("" for
	// the original); SourceVersion is the version of the source it matches (0: none). Outdated: the
	// source is live with a newer version. Languages lists the document in every language of the
	// site, in the site's order.
	SourceLocale  string
	SourceVersion int
	Outdated      bool
	Languages     []LangState
}

// Revision is a stored copy of an entry: a "version" (each publication, numbered N from 1)
// or a "checkpoint" (a draft kept before it was replaced; N is 0).
type Revision struct {
	ID                        int64
	Kind                      string // "version" | "checkpoint"
	N                         int
	Slug                      string
	Fields, Blocks            json.RawMessage // empty in History lists
	CreatedAt                 time.Time
	CreatedBy, CreatedByToken *int64
	Note                      string // versions only
	RestoredFrom              int    // version number the published draft was restored from; 0 when none
}

// SaveInput is what a create or update carries.
type SaveInput struct {
	SiteID         int64
	Locale, Slug   string
	Fields, Blocks json.RawMessage
	Version        string // updates only
	By             int64
}

// TrashDays is how many days a trashed entry is kept before it is erased for good.
const TrashDays = 30

// TrashedEntry is one language of a trashed document.
type TrashedEntry struct {
	ID, Locale, Slug, Title string
	Before                  string // what the entry was when trashed: "published" | "changed" | "draft"
}

// TrashedDoc is one trash row: a document trashed at once (every language under one TrashID).
type TrashedDoc struct {
	TrashID, DocID string
	TrashedAt      time.Time
	TrashedBy      int64
	Entries        []TrashedEntry
}

// TakenSlug is an address a restore cannot take back: another page holds Slug in Locale. Proposed is the next free one.
type TakenSlug struct{ EntryID, Locale, Slug, Proposed string }

// RestoreConflictError is the answer of RestoreTrash when an address or a language is taken meanwhile; nothing is
// restored. Taken lists the addresses, LocalesTaken the languages of the document that another entry of the same document holds now.
type RestoreConflictError struct {
	Taken        []TakenSlug
	LocalesTaken []string
}

func (e *RestoreConflictError) Error() string {
	var parts []string
	if len(e.Taken) > 0 {
		s := make([]string, len(e.Taken))
		for i, t := range e.Taken {
			s[i] = t.Slug + " (" + t.Locale + ")"
		}
		parts = append(parts, "addresses taken: "+strings.Join(s, ", "))
	}
	if len(e.LocalesTaken) > 0 {
		parts = append(parts, "languages taken: "+strings.Join(e.LocalesTaken, ", "))
	}
	if len(parts) == 0 {
		return "restore conflict"
	}
	return "cannot restore, " + strings.Join(parts, "; ")
}

// Collection stores the editable entries of one type. Storage, validation and statuses
// stay in the implementing module; the core serves the HTTP API over it.
//
// Create and Update write the draft only. They refuse (ValidationError) structural problems
// alone; schema problems are stored and reported in Entry.Issues, and Publish refuses while
// there are any. Every write yields a new Version; a write with a stale Version returns a
// ConflictError. An id of another site, or a revision of another entry, is ErrEntryNotFound.
//
// A document starts in the site's default language (Create refuses another locale at /locale);
// other languages are added with Translate.
type Collection interface {
	// List returns one row per document in locale; a document with no entry in that language
	// (one of the site's) is a row with ID "" and Status "missing". Fields/Blocks may be nil.
	List(ctx context.Context, siteID int64, locale string) ([]Entry, error)
	Get(ctx context.Context, siteID int64, id string) (Entry, error)
	Create(ctx context.Context, in SaveInput) (Entry, error)            // a draft, not live
	Update(ctx context.Context, id string, in SaveInput) (Entry, error) // replaces the draft
	// Publish copies the draft to the live copy and records a version with note.
	Publish(ctx context.Context, siteID int64, id, version, note string, by int64) (Entry, error)
	// Unpublish clears the live copy; the draft and the versions stay.
	Unpublish(ctx context.Context, siteID int64, id, version string, by int64) (Entry, error)
	// Discard replaces the draft with the live copy, keeping the draft as a checkpoint.
	Discard(ctx context.Context, siteID int64, id, version string, by int64) (Entry, error)
	// Restore replaces the draft with revision rev, keeping the draft as a checkpoint.
	Restore(ctx context.Context, siteID int64, id string, rev int64, version string, by int64) (Entry, error)
	History(ctx context.Context, siteID int64, id string) ([]Revision, error) // newest first, no content
	Revision(ctx context.Context, siteID int64, id string, rev int64) (Revision, error)
	// Delete moves one language entry to the trash as person by, at version, and returns the trash id (the
	// restore handle). The entry vanishes from every list, page and address of the site; the languages
	// translated from it lose their source (never Outdated again). The trash keeps it TrashDays days.
	Delete(ctx context.Context, siteID int64, id, version string, by int64) (trashID string, err error)
	// DeleteDocument moves every language of entry id's document to the trash at once as person by, id at
	// version (another is a ConflictError and nothing goes), under one trash id; it returns the entries moved.
	DeleteDocument(ctx context.Context, siteID int64, id, version string, by int64) (trashID string, gone []Entry, err error)
	// Trash lists the site's trashed documents, newest first.
	Trash(ctx context.Context, siteID int64) ([]TrashedDoc, error)
	// RestoreTrash brings the trash row trashID back whole as drafts (nothing goes live) by person by, or not
	// at all. slugs maps an entry id to a new slug for an address taken meanwhile. A taken address or
	// language with no fix is a *RestoreConflictError and nothing is restored.
	RestoreTrash(ctx context.Context, siteID int64, trashID string, slugs map[string]string, by int64) ([]Entry, error)
	// PurgeTrash erases the trash row trashID for good, with its history, and returns the entries erased as they were.
	PurgeTrash(ctx context.Context, siteID int64, trashID string) ([]Entry, error)
	// PurgeTrashBefore erases for good every trash row of any site trashed before cutoff and returns the entries erased.
	PurgeTrashBefore(ctx context.Context, cutoff time.Time) ([]Entry, error)
	// Translate adds the document of entry id in locale, as a draft by by: mode "copy" starts
	// from the entry's live copy (its draft when never published), "empty" from nothing.
	Translate(ctx context.Context, siteID int64, id, locale, mode string, by int64) (Entry, error)
	// MarkUpToDate records that translation id matches its source's live version sourceVersion, the one
	// reviewed (any other live version, or none, is ErrSourceChanged); it makes no version.
	MarkUpToDate(ctx context.Context, siteID int64, id, version string, sourceVersion int, by int64) (Entry, error)
}

// Addresser is implemented by a Collection whose entries have public addresses (content's collections do); the
// admin API then shows each entry's real address and the start of a new one's. A Collection without it shows none.
type Addresser interface {
	// Addresses are the public paths of entries within their languages, in order, each by its draft Slug (and Locale,
	// DocID): "/blog/hello", "/blog/category/tutorials/go"; "" for an entry without one (a missing row). The core
	// adds the language prefix the public site uses (site.PublicURL).
	Addresses(ctx context.Context, siteID int64, entries []Entry) []string
	// AddressBase is the path of a new entry within its language up to its slug: "/blog/" ("/" for pages); "" when
	// the type's entries have no address.
	AddressBase() string
}

// LiveChecker is implemented by a Collection that can run its schema, theme and advice checks on the published copy of
// an entry (content's collections do): an audit of live copies reuses the same rules Get runs on the draft.
type LiveChecker interface {
	// CheckLive checks the published copy of entry id on site siteID, returning the same issues and warnings Get
	// returns for a draft (with the default language's live shared fields overlaid). ok is false when the entry is
	// not published; ErrEntryNotFound when it does not exist.
	CheckLive(ctx context.Context, siteID int64, id string) (issues, warnings []FieldError, ok bool, err error)
}

// BlockRestorer is implemented by a Collection that can copy one block from a past revision into the current draft
// without touching the slug, fields or other blocks (content's collections do).
type BlockRestorer interface {
	// RestoreBlock copies the block identified by blockID (or 0-based blockIndex when blockID is empty; pass -1
	// when no index is given) from revision rev into the current draft at version, keeping the replaced draft as
	// a checkpoint. If a block with the same id exists in the draft it is replaced in place; otherwise it is
	// inserted right after the nearest preceding block from rev that still exists in the draft, or at index 0.
	RestoreBlock(ctx context.Context, siteID int64, id string, rev int64, blockID string, blockIndex int, version string, by int64) (Entry, error)
}

// CollectionPerms are the permission ids guarding a type. An empty id grants nobody.
type CollectionPerms struct{ Create, Edit, EditOwn, Publish, Delete string }

// CollectionDef declares an editable type.
type CollectionDef struct {
	Type, Label, Section string // "pages.page", "Pages", "content"
	Order                int
	TitleField           string                                    // "title"
	FixedSlugs           []string                                  // slugs that cannot be renamed or deleted ("home")
	Fields               json.RawMessage                           // JSON Schema of fields
	Blocks               func(theme string) map[string]BlockSchema // block types on a site with theme: the modules' and the theme's
	Perms                CollectionPerms
	Impl                 Collection
	// DescriptionField is the field holding the meta description ("description" for pages, "summary" for
	// projects): the admin's SEO section edits it. Empty: "description" when the schema has a string one.
	DescriptionField string
	// Preview renders the draft of e (its Slug, Fields and Blocks) like the public page, with the
	// module's Renderer and the request it is given; the core serves it at /_preview/{token}.
	// Nil means the type has no preview.
	Preview func(w http.ResponseWriter, r *http.Request, e Entry)
	// Labels are admin string keys (Registrar.Strings) the generic screens show for the type; an empty
	// key falls back to the core's generic text.
	Labels CollectionLabels
	// Route is the admin route of the type's menu item; empty: "/c/"+Type.
	Route string
	// Icon is the panel icon of the type's item, one of ItemIcons; empty: the group's own icon. An unknown name is a
	// registration error.
	Icon string
	// Group is the Content panel group the type's item shows in: GroupTypes, GroupWorkflow, GroupFooter or a group
	// some module declares with Registrar.PanelGroup (checked after every module registered); empty: GroupTypes.
	Group string
	// Kind is a free tag the admin reads to pick a screen ("taxonomy" for vocabularies); empty: a generic type.
	Kind string
	// Prefill gives the starting fields of a new entry made by userID on site siteID ({"author": "<document id>"}).
	// On create, each key the request does not carry is filled from it; a key the request carries wins. Nil: nothing.
	Prefill func(ctx context.Context, siteID, userID int64) map[string]any
	// ListFields are the top-level field names the admin's list shows next to the title ("tags", "author"), in
	// order; the manifest carries them as collections[].listFields.
	ListFields []string
}

// CollectionLabels are the string keys naming a type on the generic screens.
type CollectionLabels struct {
	Singular  string // "Page": the kind of the entry in the editor
	Plural    string // "Pages": the list heading
	New       string // "New page": the create button and the title of an unsaved entry
	Empty     string // "No pages yet": the empty list
	EmptyBody string // "Create the first page and it will show up here.": below Empty, for those who may create
}

// BlockSchema describes one block type of a collection. Icon (one of BlockIcons) and Group (one of BlockGroups) place
// it in the editor's "/" menu and on its card; empty: the generic icon, the Sections group.
type BlockSchema struct {
	Label  string
	Schema json.RawMessage
	Icon   string
	Group  string
	// Kind marks a block the core treats apart: BlockKindGlobal, a reference to a global block (offered whatever the
	// theme's supports, never in the "/" Blocks list). Empty: an ordinary block.
	Kind string
	// Prepared: the template gets data a prepare step reshaped (a module Def.Prepare, a theme's PrepareBlock, the
	// listing's items), not the data as stored. Theme check does not check the type's field reads.
	Prepared bool
}

// BlockKindGlobal is the BlockSchema.Kind of the block that places a global block (stored once per site) in an entry.
const BlockKindGlobal = "global"

// BlockIcons are the names of the icons a block type may show (lucide names; the admin draws the same set). The
// blocks module refuses any other name when a type is defined.
var BlockIcons = []string{
	"pilcrow", "heading", "list", "quote", "code", "minus", "image", "images", "video", "panel-top", "square",
	"layout-grid", "chart-column", "clock", "info", "mouse-pointer-click", "list-ordered", "text-cursor-input",
	"download", "puzzle", "key-round", "newspaper", "star", "link", "list-checks", "terminal", "table", "circle-help",
	"rows-3", "building", "monitor", "tag", "footprints", "sparkles", "briefcase", "box",
}

// BlockGroups are the groups of the editor's "/" menu a block type may name; empty means BlockGroupSections.
const (
	BlockGroupText     = "text"
	BlockGroupMedia    = "media"
	BlockGroupSections = "sections"
)

var BlockGroups = []string{BlockGroupText, BlockGroupMedia, BlockGroupSections}

// Sections of the admin menu: the ids a MenuItem's, a CollectionDef's and a SettingsGroup's Section take. Content, Media
// and Messages belong to the main area of the admin (one rail entry each; Messages is shown as Inbox), the Site ones to
// the site's settings, Workspace to the installation's.
const (
	SectionContent     = "content"
	SectionMedia       = "media"
	SectionMessages    = "messages"
	SectionSiteGeneral = "site.general"
	SectionSiteLook    = "site.look"
	SectionSiteSearch  = "site.search"
	SectionSiteAccess  = "site.access"
	SectionWorkspace   = "workspace"
)

// Groups of the content section's panel: the ids a MenuItem's Group takes there, besides the groups modules declare
// (PanelGroup). Types holds the content types (and any content item naming no group), Workflow the screens about
// publishing, Footer what is pinned to the panel's bottom (Trash). Other sections have no groups.
const (
	GroupTypes    = "types"
	GroupWorkflow = "workflow"
	GroupFooter   = "footer"
)

// PanelGroup is a group of the Content panel a module declares (types grouped by module): the admin shows it,
// headed by Label, between Types and Workflow, ordered by Order and then ID, while it holds an item the person sees.
// Label is plain text, like a menu item's.
type PanelGroup struct {
	ID, Label string
	Order     int
}

// MenuItem is an entry of the admin menu, shown when the user holds Perm (empty: any
// role on the site) and, with Owner, only to owners. Icon names its panel icon (ItemIcons). Group places it in a group of its section's panel (GroupTypes,
// GroupWorkflow, GroupFooter or a declared PanelGroup; content only); an unknown group is a registration error.
// Screen names a screen of the module's admin extension (Registrar.AdminExtension) that the admin draws at Route,
// which must then be /x/<module> or start with /x/<module>/.
type MenuItem struct {
	Section, ID, Label, Route, Perm string
	Order                           int
	Owner                           bool
	Group                           string
	Icon                            string // one of ItemIcons; empty: the group's own icon
	Screen                          string // a screen the module's admin extension exports; empty: a core screen
}

// ItemIcons are the names of the icons a panel item may show (the admin draws lucide FileText, Newspaper, Package,
// FolderTree, Tag, UserRound, Box).
var ItemIcons = []string{"file", "newspaper", "package", "folder-tree", "tag", "user", "box"}
