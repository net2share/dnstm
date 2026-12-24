package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/golden"
)

// Every field of config.json, with its type and tag options.
func TestConfigFields(t *testing.T) {
	var out strings.Builder
	listFields(t, &out, "", reflect.TypeOf(Config{}))
	golden.Check(t, "config-fields.txt", out.String())
}

func listFields(t *testing.T, out *strings.Builder, prefix string, typ reflect.Type) {
	for i := range typ.NumField() {
		f := typ.Field(i)
		tag, ok := f.Tag.Lookup("json")
		if !ok || !f.IsExported() || f.Anonymous {
			t.Fatalf("%s.%s: every config field is exported and has a json tag", typ, f.Name)
		}
		if tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		path := prefix + name
		ft, kind := f.Type, ""
		if ft.Kind() == reflect.Pointer { // unset is not the same as zero
			kind = "*"
		}
		for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
			if ft.Kind() == reflect.Slice {
				path += "[]"
			}
			ft = ft.Elem()
		}
		fmt.Fprintln(out, strings.TrimSpace(fmt.Sprintf("%s %s %s", path, kind+ft.Kind().String(), options)))
		if ft.Kind() == reflect.Struct {
			listFields(t, out, path+".", ft)
		}
	}
}
