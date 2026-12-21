---
fits: [simple-site, text-pages, fallback-theme]
industries: [any]
character: plain and minimal, system fonts, one narrow text column, light only
setup: S
---
## For the client
A plain, fast look that every installation has: readable text pages with a header menu and a footer. It suits a
simple site or a placeholder while a designed theme is being made; it is not a branded design.

## Gives
- A header with the logo and site name and the header menu; a footer with the footer menu and the site name.
- A language switcher on pages that exist in two or more languages.
- Page template: optional cover image, title, then the page blocks.
- Templates for the blocks of the `blocks` module (hero, image, gallery, quote, code, divider, listing of pages as
  cards); form styles for the `forms` module; the `seo` head when that module is on; the frame that module pages
  (blog) are printed in.
- 404, 500 and "no content yet" pages; English and Ukrainian interface strings.
- One page starter: a landing page (hero, paragraph, listing).

## Customisation
- Theme settings: one accent colour, for links in the page text and the focus outline of form fields. Nothing else
  is configurable in the admin.
- Fonts, colours beyond the accent, layout widths, dark mode or a new header need a copy of the theme and CSS or
  template changes.

## Limits
- No dark mode, no web fonts, no icons, no animations.
- Single narrow column (about 42rem): no sidebars, no wide or full-bleed sections, no multi-column layouts.
- No theme blocks of its own: only the blocks of the `blocks` module.
- Styling is deliberately bare; a client who wants a branded look needs another theme or a copy styled for them.

## Extension points
- `openholm theme copy default` without `--id` (M): the copy in the client's repo takes this theme's place; change its templates and CSS freely.
- `theme.json` `presets` and `settings` in such a copy (S): other image sizes, more theme settings.
