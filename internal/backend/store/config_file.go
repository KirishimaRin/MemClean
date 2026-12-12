package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"memclean/internal/backend/memory"
)

// diskConfig adapts on-disk settings only. UpdateConfig still takes a complete,
// validated Config in the current format.
type diskConfig struct{ Config }

func (d *diskConfig) UnmarshalJSON(data []byte) error {
	fields, err := configFields(data)
	if err != nil {
		return err
	}
	cfg := DefaultConfig()
	recognized := len(fields) == 0 // {} is the default configuration.
	current := fields[:0]
	for _, f := range fields {
		migrated, err := migrateFlatSetting(f, &cfg)
		if err != nil {
			return fmt.Errorf("%s: %w", f.key, err)
		}
		if migrated {
			recognized = true
		} else {
			current = append(current, f)
		}
	}
	// Overlay current fields last so a current mask or nested setting takes
	// precedence over its flat predecessor regardless of document order.
	matched, err := overlaySettings(current, reflect.ValueOf(&cfg).Elem())
	if err != nil {
		return err
	}
	if !recognized && !matched {
		return errors.New("object contains no recognized MemClean settings")
	}
	d.Config = cfg
	return nil
}

type configField struct {
	key string
	raw json.RawMessage
}

var flatRegionKeys = map[string]memory.Region{
	"workingset": memory.WorkingSet, "filecache": memory.SystemFileCache,
	"standby": memory.StandbyList, "lowstandby": memory.LowPriorityStandbyList,
}

func migrateFlatSetting(f configField, cfg *Config) (bool, error) {
	key := strings.ToLower(f.key)
	if bit, ok := flatRegionKeys[key]; ok {
		var enabled bool
		if err := decodeSetting(f.raw, &enabled); err != nil {
			return false, err
		}
		if enabled {
			cfg.Regions |= bit
		} else {
			cfg.Regions &^= bit
		}
		return true, nil
	}
	if key == "closetotray" {
		return true, decodeSetting(f.raw, &cfg.General.CloseToTray)
	}
	if key == "hotkey" && (string(f.raw) == "true" || string(f.raw) == "false") {
		cfg.Hotkey.Enabled = string(f.raw) == "true"
		return true, nil
	}
	return false, nil
}

// UnmarshalJSON provides a complete validated value. Retain source order so
// repeated objects merge as they did with encoding/json's struct decoder.
func configFields(data []byte) ([]configField, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if token != json.Delim('{') {
		return nil, errors.New("expected a settings object")
	}
	var fields []configField
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		fields = append(fields, configField{key.(string), raw})
	}
	return fields, nil
}

// Use Config's JSON tags as the schema, so new settings automatically gain
// default inheritance, null checks, and support for neighboring unknown keys.
func overlaySettings(fields []configField, dst reflect.Value) (bool, error) {
	matched := false
	for i := 0; i < dst.NumField(); i++ {
		key := dst.Type().Field(i).Tag.Get("json")
		for _, f := range fields {
			if !strings.EqualFold(f.key, key) {
				continue
			}
			matched = true
			if err := overlayField(f.raw, dst.Field(i)); err != nil {
				return false, fmt.Errorf("%s: %w", key, err)
			}
		}
	}
	return matched, nil
}

func overlayField(raw json.RawMessage, dst reflect.Value) error {
	if dst.Kind() != reflect.Struct {
		return decodeSetting(raw, dst.Addr().Interface())
	}
	nested, err := configFields(raw)
	if err != nil {
		return err
	}
	_, err = overlaySettings(nested, dst)
	return err
}

func decodeSetting(raw json.RawMessage, dst any) error {
	if string(raw) == "null" {
		return errors.New("setting cannot be null")
	}
	return json.Unmarshal(raw, dst)
}
