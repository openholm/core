package admin

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"openholm.com/core/version"
)

// The SDK the admin serves to module extensions has one version: version.AdminSDK, the runtime's SDK_VERSION and the
// package of the preset.
func TestAdminSDKVersion(t *testing.T) {
	src, err := os.ReadFile("src/sdk/version.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`SDK_VERSION = "([^"]+)"`).FindSubmatch(src)
	if m == nil || string(m[1]) != version.AdminSDK {
		t.Errorf("src/sdk/version.ts says %q, version.AdminSDK is %q", m, version.AdminSDK)
	}
	raw, err := os.ReadFile("sdk/package.json")
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct{ Version string }
	if err := json.Unmarshal(raw, &pkg); err != nil || pkg.Version != version.AdminSDK {
		t.Errorf("sdk/package.json version %q (%v), version.AdminSDK is %q", pkg.Version, err, version.AdminSDK)
	}
}
