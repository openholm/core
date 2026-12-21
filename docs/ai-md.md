# `ai.md`: describing a part for the catalog

Every library module, every library theme and the core carry an `ai.md`: a short, hand-written description an AI
reads to plan client sites from the library. `openholm catalog` merges these files with the facts the code registers
(blocks, settings, routes, permissions, commands, theme menus and starters) into one Markdown document and one JSON
file. The prose says what a part is for and what it cannot do; the facts come from the code and are never repeated
in `ai.md`.

## Where it lives

- Module: `ai.md` in the module's package dir, embedded with `//go:embed ai.md` and returned by `AIDoc() []byte`
  (`module.Described`).
- Theme: `ai.md` in the theme's package dir. `//go:embed *` already puts it in `Files()`; nothing else to do.
- Core: `catalog/core.ai.md` (`catalog.CoreDoc`), in the module format.

## Format

English. YAML front matter, then fixed `## ` sections, in any order, each once, none empty, no others. Text between
the front matter and the first `## ` section is an error.

Front matter:

| Key | Required | Value |
|-----|----------|-------|
| `fits` | yes | list of site needs the part covers, lowercase kebab-case (`contact-form`, `lead-capture`) |
| `industries` | yes | list of kebab-case words, or `[any]` |
| `setup` | yes | `S`, `M` or `L`: switching the part on and configuring it for one client (size scale below) |
| `character` | themes only | one line on the look: palette, fonts, mood, light/dark |
| `internal` | no | `true` for a part the planner must not offer to clients (a reference theme) |

`fits` is a free vocabulary, but reuse the words other parts use: the catalog lists every word with the parts that
use it, so near-duplicates show up there.

Sections of a module (and the core):

- `## For the client`: one or two sentences in plain words on what the client's site gets. The owner lifts this into
  the client's document.
- `## Gives`: what editors get in the admin and what visitors get on the site.
- `## Limits`: what it does not do (see below).
- `## Extension points`: how the part can be extended in a client's repo without changing it.

A theme has the same sections plus `## Customisation`: what the theme settings change, and what needs code.

Each extension point is one list line (a line wrapped onto the next one fails): the mechanism, which holds a name
in backticks and may have plain words before and after it, then the size in parentheses, a colon and what it allows:

```markdown
- `forms.submitted` event (S): send each message to a CRM.
- Template override `forms/form.html` in the theme (S): another form layout.
```

List only mechanisms that exist in the code today. A part without any writes one line: `- none`.

Not in `ai.md`: block lists, setting names, dependencies, routes, versions, prices, client names. The catalog takes
the facts from the code; prices live outside the library.

`openholm catalog --strict` fails on a missing or malformed `ai.md`: front
matter missing or not parsing, a required key missing or empty, `setup` not S/M/L, `character` missing on a theme or
present on a module, a required section missing or empty, an unknown section, text before the first section, an
extension point line without a mechanism or a size. Without `--strict` a malformed `ai.md` prints its part as "no
description" with a warning; a part with no `ai.md` at all is printed as "no description" without a warning.

## Size scale

| Size | Meaning |
|------|---------|
| `S` | configuration in the admin or a few lines of template, up to about half a day |
| `M` | about one to two days, some code (an adapter, a template set) or heavy configuration |
| `L` | several days, a substantial piece of code in the client's repo |

`setup` and every extension point carry one of these sizes. The planner turns sizes into a fixed price, so size the
work for one client, honestly, including configuration and checking.

## Writing limits

An AI that over-promises a part produces a wrong fixed price. So:

- State what the part does not do, plainly and specifically: "no payments", "no multi-step forms", "one form per
  page block". Vague modesty ("may not suit every case") helps nobody.
- Name the nearby needs a client is likely to assume are covered and are not (a contact form module that does not
  store files; a blog without comments).
- Name hard numbers when the code has them (maximum sizes, counts, languages).
- No marketing words: "powerful", "seamless", "flexible", "beautiful". Describe, do not sell.
- When a limit can be lifted through an extension point, say so under Extension points, with its size.

## Example: a module

The two examples show the format; the module and the theme in them are made up.

```markdown
---
fits: [callback-request, lead-capture]
industries: [any]
setup: S
---
## For the client
A "call me back" button on any page: the visitor leaves a name and a phone number, the team gets a message.

## Gives
- Editors put the button on a page as a block and choose the text and the people to notify.
- Visitors get a short form with a phone check and a thank-you text in their language.
- Requests land in an admin list, with a notification e-mail.

## Limits
- No calendar or time slots: the visitor cannot pick when to be called.
- No SMS or messenger notifications, e-mail only.
- No CRM: requests stay in Openholm unless an adapter sends them on.

## Extension points
- `callback.requested` event (M): a small module in the client's repo sends each request to a CRM.
- Template override `modules/callback/` in the theme (S): another button and form layout.
```

## Example: a theme

```markdown
---
fits: [studio-site, portfolio, contact-page]
industries: [design, architecture]
character: calm, off-white and charcoal, one serif for headings, light only
setup: S
---
## For the client
A quiet site for a small studio: a home page with selected work, project pages and a contact page.

## Gives
- Home blocks: a large statement, a grid of projects, a short team section.
- Header and footer menus, a language switcher.

## Customisation
- Theme settings: the accent colour and the heading font from a short list.
- Another layout or new block types need a copy of the theme and template work.

## Limits
- Light only; no dark mode.
- No shop or price lists; no blog layout of its own.

## Extension points
- `openholm theme copy studio` (M): a copy in the client's repo with its own templates and styles.
- `blocks/<type>.schema.json` in such a copy (S): one more theme block.
```
