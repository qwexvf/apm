package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/qwexvf/apm/internal/fsutil"
)

// Settings is the enabledPlugins part of ~/.claude/settings.json. The file
// is the user's own and often large and hand-formatted, so Save rewrites
// only the enabledPlugins value and keeps every other byte as it was.
type Settings struct {
	EnabledPlugins map[string]bool
	raw            []byte // file as read; nil when it did not exist
	loaded         map[string]bool
}

// LoadSettings reads settings.json from claudeDir.
func LoadSettings(claudeDir string) (*Settings, error) {
	path := filepath.Join(claudeDir, "settings.json")
	s := &Settings{EnabledPlugins: map[string]bool{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("read settings.json: %w", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("parse settings.json: %w", err)
	}
	if v, ok := top["enabledPlugins"]; ok {
		if err := json.Unmarshal(v, &s.EnabledPlugins); err != nil {
			return nil, fmt.Errorf("parse enabledPlugins: %w", err)
		}
	}
	s.raw = data
	s.loaded = maps.Clone(s.EnabledPlugins)
	return s, nil
}

// Save writes settings.json when enabledPlugins changed.
func (s *Settings) Save(claudeDir string) error {
	if s.raw != nil && maps.Equal(s.loaded, s.EnabledPlugins) {
		return nil
	}
	value, err := json.MarshalIndent(s.EnabledPlugins, "  ", "  ")
	if err != nil {
		return err
	}
	var out []byte
	if s.raw == nil {
		out = []byte("{\n  \"enabledPlugins\": " + string(value) + "\n}\n")
	} else if out, err = setTopLevelKey(s.raw, "enabledPlugins", value); err != nil {
		return fmt.Errorf("update settings.json: %w", err)
	}
	if err := fsutil.WriteAtomic(filepath.Join(claudeDir, "settings.json"), out, 0644); err != nil {
		return err
	}
	s.raw, s.loaded = out, maps.Clone(s.EnabledPlugins)
	return nil
}

// EnablePlugin sets the plugin enabled state.
func (s *Settings) EnablePlugin(id string, enabled bool) {
	s.EnabledPlugins[id] = enabled
}

// DisablePlugin removes the plugin entry entirely.
func (s *Settings) DisablePlugin(id string) {
	delete(s.EnabledPlugins, id)
}

// setTopLevelKey returns data with the value of the top-level key replaced
// by value, or the key appended when absent. Everything else in data is
// copied unchanged.
func setTopLevelKey(data []byte, key string, value []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("top level is not an object")
	}
	lastEnd := int64(-1) // end offset of the last value seen
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		afterKey := dec.InputOffset()
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		end := dec.InputOffset()
		if tok == key {
			start := end - int64(len(v))
			if start < afterKey {
				return nil, errors.New("cannot locate value")
			}
			return splice(data, start, end, value), nil
		}
		lastEnd = end
	}
	entry := []byte("\"" + key + "\": ")
	entry = append(entry, value...)
	if lastEnd < 0 {
		open := bytes.IndexByte(data, '{')
		return splice(data, int64(open)+1, int64(open)+1, append(append([]byte("\n  "), entry...), '\n')), nil
	}
	return splice(data, lastEnd, lastEnd, append([]byte(",\n  "), entry...)), nil
}

func splice(data []byte, start, end int64, insert []byte) []byte {
	out := make([]byte, 0, len(data)+len(insert))
	out = append(out, data[:start]...)
	out = append(out, insert...)
	return append(out, data[end:]...)
}
