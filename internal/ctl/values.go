package ctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Values given on the command line, or in a file it names.

// jsonValue reads a value of the command line: valid JSON (numbers, true or
// false, null, objects, lists, "quoted text") is that, any other text is a text.
func jsonValue(s string) any {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err == nil {
		return v
	}
	return s
}

// keyValues turns repeated KEY=VALUE flags into a map: the values as jsonValue
// reads them or, with raw, as they were typed.
func keyValues(pairs []string, raw bool) (map[string]any, error) {
	out := map[string]any{}
	for _, pair := range pairs {
		k, v, ok := strings.Cut(pair, "=")
		if k = strings.TrimSpace(k); !ok || k == "" {
			return nil, fmt.Errorf("%q: use KEY=VALUE", pair)
		}
		if raw {
			out[k] = v
		} else {
			out[k] = jsonValue(v)
		}
	}
	return out, nil
}

// readDoc reads JSON or YAML given with --data, or from a file ("-" is standard
// input). With neither it answers nil.
func readDoc(inline, file string) (any, error) {
	data := []byte(inline)
	switch {
	case inline != "" && file != "":
		return nil, errors.New("use --data or --file, not both")
	case inline == "" && file == "":
		return nil, nil
	case file != "":
		var err error
		if data, err = readInput(file); err != nil {
			return nil, err
		}
	}
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil { // JSON is YAML too
		return nil, fmt.Errorf("read the data: %w", err)
	}
	return v, nil
}
