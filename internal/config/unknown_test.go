package config

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestUnknownKeys(t *testing.T) {
	data := []byte(`{
		"listen": {"address": "0.0.0.0:53", "adress": "x"},
		"backends": [{"tag": "socks", "type": "socks", "address": "127.0.0.1:1080", "socks": {"user": "u", "pasword": "p"}}],
		"tunnels": [
			{"tag": "d1", "transport": "dnstt", "backend": "socks", "domain": "d.example.com", "dnstt": {"mtu": 1232, "keep_alive": "5s"}},
			{"Tag": "s1", "transport": "slipstream", "backend": "socks", "domain": "s.example.com"}
		],
		"route": {"mode": "multi"},
		"extra": true
	}`)
	got, err := UnknownKeys(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"backends[0].socks.pasword", "extra", "listen.adress", "tunnels[0].dnstt.keep_alive"}
	if !slices.Equal(got, want) {
		t.Errorf("UnknownKeys = %v, want %v", got, want)
	}
}

func TestUnknownKeysNoneInAFullConfig(t *testing.T) {
	// Every field set, so a field whose tag the walk misreads shows up.
	var cfg Config
	fill(reflect.ValueOf(&cfg).Elem())
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnknownKeys(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > 0 {
		t.Errorf("a marshalled config has unknown keys: %v", got)
	}
	if n := strings.Count(string(data), ":"); n < 40 {
		t.Errorf("the filled config has only %d keys; fill missed fields", n)
	}
}

// fill sets every field reachable from v to a non-zero value.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fill(v.Field(i))
			}
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(k)
		fill(e)
		v.SetMapIndex(k, e)
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	}
}

func TestUnknownKeysCaseFolding(t *testing.T) {
	// encoding/json matches keys case-insensitively, with Unicode folding
	// ("ſ" folds to "s").
	got, err := UnknownKeys([]byte(`{"LISTEN": {"Address": "x"}, "liſten": {}, "Route": {"MODE": "multi"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > 0 {
		t.Errorf("keys json accepts were reported: %v", got)
	}
}
