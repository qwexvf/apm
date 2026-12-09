package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/qwexvf/apm/internal/fsutil"
)

const marketplaceFile = "plugins/known_marketplaces.json"

// KnownMarketplaces is the known_marketplaces.json structure.
type KnownMarketplaces map[string]MarketplaceRecord

type MarketplaceRecord struct {
	Source          MarketplaceRecordSource `json:"source"`
	InstallLocation string                  `json:"installLocation"`
	LastUpdated     string                  `json:"lastUpdated"`
	extra           map[string]json.RawMessage
}

type marketplaceRecordJSON MarketplaceRecord

func (m *MarketplaceRecord) UnmarshalJSON(data []byte) error {
	var known marketplaceRecordJSON
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	extra, err := unknownKeys(data, "source", "installLocation", "lastUpdated")
	if err != nil {
		return err
	}
	*m = MarketplaceRecord(known)
	m.extra = extra
	return nil
}

func (m MarketplaceRecord) MarshalJSON() ([]byte, error) {
	return withExtra(marketplaceRecordJSON(m), m.extra)
}

type MarketplaceRecordSource struct {
	Source string `json:"source"` // "github"
	Repo   string `json:"repo"`   // "org/repo"
}

// LoadKnownMarketplaces reads known_marketplaces.json from claudeDir.
func LoadKnownMarketplaces(claudeDir string) (KnownMarketplaces, error) {
	path := filepath.Join(claudeDir, marketplaceFile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return KnownMarketplaces{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	m := KnownMarketplaces{}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse known_marketplaces.json: %w", err)
	}
	return m, nil
}

// Save writes known_marketplaces.json.
func (km KnownMarketplaces) Save(claudeDir string) error {
	// ensure all records have lastUpdated before writing
	now := time.Now().UTC().Format(time.RFC3339)
	for id, rec := range km {
		if rec.LastUpdated == "" {
			rec.LastUpdated = now
			km[id] = rec
		}
	}
	data, err := json.MarshalIndent(km, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(filepath.Join(claudeDir, marketplaceFile), append(data, '\n'), 0644)
}

// Add registers a marketplace.
func (km KnownMarketplaces) Add(id, repo, installLocation string) {
	km[id] = MarketplaceRecord{
		Source:          MarketplaceRecordSource{Source: "github", Repo: repo},
		InstallLocation: installLocation,
		LastUpdated:     time.Now().UTC().Format(time.RFC3339),
	}
}

// Repo returns the github repo for a marketplace ID, or "".
func (km KnownMarketplaces) Repo(id string) string {
	if r, ok := km[id]; ok {
		return r.Source.Repo
	}
	return ""
}
