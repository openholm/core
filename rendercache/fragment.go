package rendercache

import (
	"context"
	"fmt"
	"html/template"
	"slices"
)

// Fragment returns the HTML render gives for (site, theme, name, keys), from the cache when it is there.
// The tags render reported are stored with it and reported again on every hit, so the page showing the
// fragment is dropped with it. Every DropFragments, and any drop of the site that matches its tags, removes
// it. Outside a request the cache serves (a POST, a preview) render simply runs.
//
// keys must name everything the fragment depends on beyond the site and theme: the language when it
// prints one, the document when it shows one.
func (c *Cache) Fragment(ctx context.Context, siteID int64, theme, name string, keys []any,
	render func() (template.HTML, error)) (template.HTML, error) {
	st := state(ctx)
	if st == nil {
		return render()
	}
	key := fragKey{siteID, theme, name, fmt.Sprintf("%#v", keys)}
	if e := c.get(key); e != nil {
		Tag(ctx, e.tags...)
		return template.HTML(e.body), nil
	}
	epoch := c.begin()
	rec := &recording{tags: map[string]struct{}{}}
	st.mu.Lock()
	st.open = append(st.open, rec)
	st.mu.Unlock()
	out, err := render()
	st.mu.Lock()
	if i := slices.Index(st.open, rec); i >= 0 {
		st.open = slices.Delete(st.open, i, i+1)
	}
	tags, noStore := sortedSet(rec.tags), rec.noStore
	st.mu.Unlock()
	if err != nil {
		return "", err
	}
	// Like the page store: a render that outlived its request may hold what a failed read left out.
	if !noStore && ctx.Err() == nil {
		c.put(&entry{key: key, site: siteID, tags: tags, body: []byte(out)}, epoch)
	}
	return out, nil
}
