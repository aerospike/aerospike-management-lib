package asconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var errYAML = errors.New("invalid yaml config")

// readYAML reads a config in YAML. If strict, what toConf and flattenConf would leave out
// or change is an error.
func readYAML(src []byte, strict bool) (map[string]any, error) {
	var data map[string]any

	if !strict {
		err := yaml.Unmarshal(src, &data)
		return data, err
	}

	decoder := yaml.NewDecoder(bytes.NewReader(src))
	if err := decoder.Decode(&data); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}

	var next any
	if err := decoder.Decode(&next); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}

		return nil, fmt.Errorf("%w: more than one document", errYAML)
	}

	if err := checkYAMLSection("", data); err != nil {
		return nil, err
	}

	return data, nil
}

func checkYAMLSection(path string, section map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(section)) {
		at := strings.TrimPrefix(path+"."+key, ".")

		// These would be taken for a part of the keys that flattenConf makes.
		if strings.ContainsAny(key, ".{}<>") {
			return fmt.Errorf("%w: %q: the name of a setting has a character that isn't allowed", errYAML, at)
		}

		if err := checkYAMLValue(at, key, section[key]); err != nil {
			return err
		}
	}

	return nil
}

func checkYAMLValue(path, key string, value any) error {
	switch v := value.(type) {
	case map[string]any:
		return checkYAMLSection(path, v)
	case []any:
		return checkYAMLList(path, key, v)
	case time.Time:
		return fmt.Errorf("%w: %s: put quotes around a value that looks like a date", errYAML, path)
	case float64:
		// Every number in a config is a whole one.
		if v != math.Trunc(v) || math.Abs(v) >= math.MaxUint64 {
			return fmt.Errorf("%w: %s: not a whole number", errYAML, path)
		}
	case map[any]any:
		return fmt.Errorf("%w: %s: put quotes around the names in it", errYAML, path)
	}

	return nil
}

func checkYAMLList(path, key string, list []any) error {
	named := isListSection(key) || isSpecialListSection(key)

	for i, item := range list {
		at := fmt.Sprintf("%s[%d]", path, i)

		section, isSection := item.(map[string]any)
		if named && isSection {
			if name, ok := section[KeyName].(string); !ok || name == "" {
				return fmt.Errorf("%w: %s: it needs a name, in quotes if it looks like a number, a date or true or false",
					errYAML, at)
			}
		}

		if err := checkYAMLValue(at, key, item); err != nil {
			return err
		}
	}

	return nil
}
