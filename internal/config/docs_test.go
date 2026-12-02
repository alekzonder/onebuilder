package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// yamlKeys collects the yaml keys of a struct type and of everything in it.
func yamlKeys(t reflect.Type, out map[string]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if tag == "-" || tag == "" {
			continue
		}
		out[tag] = true
		yamlKeys(f.Type, out)
	}
}

// Every key a config can have is described in docs/configuration.md and
// shown in the example config.
func TestDocsMentionEveryConfigKey(t *testing.T) {
	keys := map[string]bool{"builds": true}
	yamlKeys(reflect.TypeOf(Config{}), keys)
	yamlKeys(reflect.TypeOf(rawBuild{}), keys)
	for _, file := range []string{filepath.Join("..", "..", "docs", "configuration.md"), filepath.Join("..", "..", "examples", "myapp.yaml")} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for key := range keys {
			if !strings.Contains(text, key+":") {
				t.Errorf("%s does not mention the key %q", file, key)
			}
		}
	}
}
