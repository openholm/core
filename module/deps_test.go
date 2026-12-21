package module

import (
	"os/exec"
	"strings"
	"testing"
)

// The module contracts stay light: importing them must not compile the media store's codecs or storage drivers.
func TestModuleDepsStayLight(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	for _, heavy := range []string{"github.com/gen2brain/webp", "github.com/minio/minio-go", "openholm.com/core/media\n"} {
		if strings.Contains(string(out)+"\n", heavy) {
			t.Errorf("package module depends on %s", strings.TrimSpace(heavy))
		}
	}
}
