package file

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
)

var errNotObject = errors.New("содержимое должно быть объектом JSON")

func load(path string, dst any, validate func() error) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("файл конфигурации %s: %w", path, err)
	}
	if err := decodeExact(data, dst); err != nil {
		return fmt.Errorf("файл конфигурации %s: %w", path, err)
	}
	if err := validate(); err != nil {
		return fmt.Errorf("файл конфигурации %s: %w", path, err)
	}
	return nil
}

func decodeExact(data []byte, dst any) error {
	if trimmed := bytes.TrimSpace(data); len(trimmed) == 0 || trimmed[0] != '{' {
		return errNotObject
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	known := jsonKeys(dst)
	for key := range raw {
		if !known[key] {
			delete(raw, key)
		}
	}

	filtered, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(filtered, dst)
}

func jsonKeys(dst any) map[string]bool {
	t := reflect.TypeOf(dst).Elem()
	keys := make(map[string]bool, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys[name] = true
		}
	}
	return keys
}
