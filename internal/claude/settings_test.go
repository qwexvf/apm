package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSettings_preservesUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	raw := `{
  "model": "sonnet",
  "theme": "dark",
  "extraKnownMarketplaces": {"caveman": {"source": "github"}},
  "enabledPlugins": {"figma@claude-plugins-official": true}
}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0644); err != nil {
		t.Fatal(err)
	}

	s, err := LoadSettings(dir)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	if !s.EnabledPlugins["figma@claude-plugins-official"] {
		t.Error("expected figma plugin enabled")
	}

	// Save and verify unknown keys round-trip.
	if err := s.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}

	out := map[string]json.RawMessage{}
	data, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("re-parse: %v", err)
	}
	for _, key := range []string{"model", "theme", "extraKnownMarketplaces"} {
		if _, ok := out[key]; !ok {
			t.Errorf("key %q lost after save", key)
		}
	}
}

func TestLoadSettings_missingFile(t *testing.T) {
	s, err := LoadSettings(t.TempDir())
	if err != nil {
		t.Fatalf("expected no error for missing file, got: %v", err)
	}
	if s.EnabledPlugins == nil {
		t.Error("EnabledPlugins should be initialised")
	}
}

func TestSettings_enableDisable(t *testing.T) {
	s := &Settings{EnabledPlugins: map[string]bool{}}
	s.EnablePlugin("caveman@caveman", true)
	if !s.EnabledPlugins["caveman@caveman"] {
		t.Error("plugin should be enabled")
	}
	s.DisablePlugin("caveman@caveman")
	if _, ok := s.EnabledPlugins["caveman@caveman"]; ok {
		t.Error("plugin should be removed")
	}
}

// Regression: extraKnownMarketplaces as object must not crash LoadSettings.
func TestLoadSettings_extraKnownMarketplacesObject(t *testing.T) {
	dir := t.TempDir()
	// Claude Code stores this as an object, not an array.
	raw := `{"extraKnownMarketplaces": {"caveman": {"source": {"source": "github", "repo": "JuliusBrussee/caveman"}, "installLocation": "/home/user/.claude/plugins/marketplaces/caveman"}}}`
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0644)

	if _, err := LoadSettings(dir); err != nil {
		t.Fatalf("should not fail on object-shaped extraKnownMarketplaces: %v", err)
	}
}

func TestSettingsSave_OnlyTouchesEnabledPlugins(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"replace": {
			in:   "{\n    \"zeta\": 1,   \"model\":\"sonnet\",\n  \"enabledPlugins\": {\"a@m\": true},\n  \"env\": {\"B\": \"2\", \"A\": \"1\"}\n}\n",
			want: "{\n    \"zeta\": 1,   \"model\":\"sonnet\",\n  \"enabledPlugins\": {\n    \"a@m\": true,\n    \"b@m\": true\n  },\n  \"env\": {\"B\": \"2\", \"A\": \"1\"}\n}\n",
		},
		"append": {
			in:   "{\n  \"zeta\": 1,\n  \"env\": {\"B\": \"2\"}\n}\n",
			want: "{\n  \"zeta\": 1,\n  \"env\": {\"B\": \"2\"},\n  \"enabledPlugins\": {\n    \"a@m\": true,\n    \"b@m\": true\n  }\n}\n",
		},
		"empty object": {
			in:   "{}\n",
			want: "{\n  \"enabledPlugins\": {\n    \"a@m\": true,\n    \"b@m\": true\n  }\n}\n",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			os.WriteFile(path, []byte(c.in), 0644)
			s, err := LoadSettings(dir)
			if err != nil {
				t.Fatal(err)
			}
			s.EnablePlugin("a@m", true)
			s.EnablePlugin("b@m", true)
			if err := s.Save(dir); err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(path)
			if string(got) != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
			if !json.Valid(got) {
				t.Error("result is not valid JSON")
			}
		})
	}
}

func TestSettingsSave_UnchangedDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	in := "{ \"enabledPlugins\": {\"a@m\": true} }"
	os.WriteFile(path, []byte(in), 0644)
	s, _ := LoadSettings(dir)
	s.EnablePlugin("a@m", true)
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != in {
		t.Errorf("unchanged settings rewritten: %q", got)
	}
}
