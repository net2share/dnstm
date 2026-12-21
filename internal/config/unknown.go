package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// UnknownKeys returns the keys in a JSON config that Config has no field for,
// as paths such as "tunnels[0].dnstt.keep_alive". Loading drops such keys
// silently, so without this a typo would pass validation. Keys are matched
// case-insensitively, as encoding/json does.
func UnknownKeys(data []byte) ([]string, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	var unknown []string
	findUnknown(v, reflect.TypeFor[Config](), "", &unknown)
	sort.Strings(unknown)
	return unknown, nil
}

func findUnknown(v any, t reflect.Type, path string, unknown *[]string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch val := v.(type) {
	case map[string]any:
		switch t.Kind() {
		case reflect.Struct:
			fields := jsonFields(t)
			for key, sub := range val {
				ft, ok := fields[strings.ToLower(key)]
				if !ok {
					*unknown = append(*unknown, joinPath(path, key))
					continue
				}
				findUnknown(sub, ft, joinPath(path, key), unknown)
			}
		case reflect.Map:
			for key, sub := range val {
				findUnknown(sub, t.Elem(), joinPath(path, key), unknown)
			}
		}
	case []any:
		if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			for i, sub := range val {
				findUnknown(sub, t.Elem(), fmt.Sprintf("%s[%d]", path, i), unknown)
			}
		}
	}
}

// jsonFields maps the lower-cased JSON name of each field of struct type t,
// including the fields of embedded structs, to the field's type.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || (!f.IsExported() && !f.Anonymous) {
			continue
		}
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				for k, v := range jsonFields(ft) {
					fields[k] = v
				}
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		fields[strings.ToLower(name)] = f.Type
	}
	return fields
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
