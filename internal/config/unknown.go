package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// UnknownKeys returns the keys in a JSON config that Config has no field for,
// as paths such as "tunnels[0].dnstt.keep_alive". Loading drops such keys
// silently, so without this a typo would pass validation. Keys are matched
// as encoding/json matches them.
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
				ft, ok := fieldFor(fields, key)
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

type jsonField struct {
	name string
	typ  reflect.Type
}

// fieldFor finds the field a JSON key decodes into: the exact name first,
// then a case-insensitive match, as encoding/json does.
func fieldFor(fields []jsonField, key string) (reflect.Type, bool) {
	for _, f := range fields {
		if f.name == key {
			return f.typ, true
		}
	}
	for _, f := range fields {
		if strings.EqualFold(f.name, key) {
			return f.typ, true
		}
	}
	return nil, false
}

// jsonFields lists the JSON names and types of the fields of struct type t,
// including those promoted from embedded structs, which a field of the same
// name in t hides.
func jsonFields(t reflect.Type) []jsonField {
	var fields, promoted []jsonField
	for f := range t.Fields() {
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				promoted = append(promoted, jsonFields(ft)...)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		fields = append(fields, jsonField{name, f.Type})
	}
	for _, p := range promoted {
		if !slices.ContainsFunc(fields, func(f jsonField) bool { return f.name == p.name }) {
			fields = append(fields, p)
		}
	}
	return fields
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
