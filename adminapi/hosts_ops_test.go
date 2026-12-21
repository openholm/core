package adminapi

import (
	"fmt"
	"testing"
)

// Without the app's checks (Deps.AddHost nil) an add still refuses what is not a plain host name: the store never
// gets "https" from "https://x.example".
func TestAddHostWithoutAppChecks(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("owner@site.test", true)
	s := e.site("one.localhost")
	c := e.signIn("owner@site.test", goodPw)
	path := fmt.Sprintf("/sites/%d/hosts", s.ID)
	rec := e.do("POST", path, map[string]string{"host": "https://x.example"}, withCookie(c))
	if p := problemOf(t, rec); rec.Code != 422 || p.Code != "host_invalid" {
		t.Errorf("add https://x.example = %d %s, want 422 host_invalid", rec.Code, rec.Body)
	}
	if rec := e.do("POST", path, map[string]string{"host": "WWW.X.Example:443"}, withCookie(c)); rec.Code != 201 {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	if hs, _ := e.sites.Hosts(t.Context(), s.ID); len(hs) != 2 || hs[1] != "www.x.example" {
		t.Errorf("hosts = %v", hs)
	}
}
