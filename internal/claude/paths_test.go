package claude

import (
	"path/filepath"
	"testing"

	"github.com/qwexvf/apm/internal/ref"
)

func TestPluginInstallPath(t *testing.T) {
	p := ref.Plugin{Name: "figma", Marketplace: "official"}
	got, err := PluginInstallPath("/c", p, "v2.1.0")
	if err != nil || got != filepath.FromSlash("/c/plugins/cache/official/figma/v2.1.0") {
		t.Errorf("got %q %v", got, err)
	}
	for _, v := range []string{"..", "a/b", ""} {
		if _, err := PluginInstallPath("/c", p, v); err == nil {
			t.Errorf("version %q accepted", v)
		}
	}
}
