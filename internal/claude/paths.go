package claude

import (
	"path/filepath"

	"github.com/qwexvf/apm/internal/ref"
)

// CacheDir returns the plugin cache root: <claudeDir>/plugins/cache.
func CacheDir(claudeDir string) string {
	return filepath.Join(claudeDir, "plugins", "cache")
}

// MarketplaceCacheDir returns the marketplace clone root.
func MarketplaceCacheDir(claudeDir string) string {
	return filepath.Join(claudeDir, "plugins", "marketplaces")
}

// PluginInstallPath returns where a plugin version lives:
// <claudeDir>/plugins/cache/<marketplace>/<name>/<version>. The version
// comes from the lock, so it is checked like the other path segments.
func PluginInstallPath(claudeDir string, p ref.Plugin, version string) (string, error) {
	if err := ref.Segment("version", version); err != nil {
		return "", err
	}
	return filepath.Join(CacheDir(claudeDir), p.Marketplace, p.Name, version), nil
}

// The marketplace apm init registers.
const (
	OfficialMarketplace     = "claude-plugins-official"
	OfficialMarketplaceRepo = "anthropics/claude-plugins-official"
)
