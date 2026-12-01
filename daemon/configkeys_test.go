package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// unknownKeyWarnings is every "unknown config key" warning cfg raised.
func unknownKeyWarnings(cfg *Config) []string {
	var out []string
	for _, w := range cfg.Warnings() {
		if strings.Contains(w, "unknown config key") {
			out = append(out, w)
		}
	}
	return out
}

// THE CONFIGURATIONS MOCHIII SHIPS LOAD WITHOUT AN "UNKNOWN KEY" WARNING
// (2026-12-01). models.json sets mcp.web, and every load of it said the key was
// "being IGNORED ... whatever it was meant to set is not in effect", while the
// loader read the setting and the web tools obeyed it. The list of known keys
// had drifted from the struct the loader decodes into. A warning that fires on
// the configuration we ship teaches everyone to skip the warning.
func TestTheShippedConfigurationsRaiseNoUnknownKeyWarning(t *testing.T) {
	for _, name := range []string{"models.json", "models.agent.json"} {
		body, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		cfg, err := loadMCPConfig(t, string(body))
		if err != nil {
			t.Fatalf("loading %s: %v", name, err)
		}
		for _, w := range unknownKeyWarnings(cfg) {
			t.Errorf("%s: %s", name, w)
		}
	}
}

// EVERY KEY THE LOADER READS IS ONE IT CALLS KNOWN. Each key below was decoded
// and used, and each warned that it was ignored. A misspelling still warns:
// the fix must not have made the check accept everything.
func TestAKeyTheLoaderReadsIsNeverCalledUnknown(t *testing.T) {
	body := "{" + validTiers + `,"mcp":{
		"enabled":true,
		"web":{"disabled":true},
		"budget":{"max_turn_tokens":700000,"provider_patience_seconds":60,"spend":{"day_usd":4}},
		"servers":{"s":{"command":"/bin/echo","acknowledged_unconfined":true,
		                "env":["SOME_VAR"],"env_optional":["SOME_VAR"],"icon":"github"}}}}`
	cfg, err := loadMCPConfig(t, body)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, w := range unknownKeyWarnings(cfg) {
		t.Errorf("a key the loader reads was called unknown: %s", w)
	}

	misspelt := "{" + validTiers + `,"mcp":{"enabled":true,"wbe":{},"budget":{"max_turn_tokns":1}}}`
	cfg, err = loadMCPConfig(t, misspelt)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, want := range []string{`"mcp.wbe"`, `"mcp.budget.max_turn_tokns"`} {
		if !mentions(cfg, want) {
			t.Errorf("the misspelled key %s was not reported; warnings were %v", want, cfg.Warnings())
		}
	}
}

// jsonKeysOf names what encoding/json reads: the tag's name, the Go name when
// the tag gives none, and nothing for "-" or an unexported field.
func TestJSONKeysOfNamesWhatTheDecoderReads(t *testing.T) {
	type sample struct {
		Renamed  int `json:"renamed_key,omitempty"`
		Untagged int
		Skipped  int `json:"-"`
		OptsOnly int `json:",omitempty"`
	}
	if got, want := jsonKeysOf(sample{}), []string{"renamed_key", "Untagged", "OptsOnly"}; !slices.Equal(got, want) {
		t.Errorf("jsonKeysOf(sample) = %v, want %v", got, want)
	}
	for _, unexported := range []string{"project", "approval", "digest"} {
		if slices.Contains(jsonKeysOf(MCPServerConfig{}), unexported) {
			t.Errorf("the unexported field %q was named a config key; encoding/json never reads it", unexported)
		}
	}
}

// jsonKeysOf reads only the top level of a struct. An embedded struct would
// make it report the embedded type's name as a key and miss the fields inside,
// so a config struct that starts embedding one must teach it first.
func TestTheConfigStructsEmbedNothing(t *testing.T) {
	for _, v := range []any{MCPConfig{}, MCPBuiltinConfig{}, MCPServerConfig{}, MCPBudgetConfig{},
		MCPTaskBudgetConfig{}, MCPCorrectionConfig{}} {
		typ := reflect.TypeOf(v)
		for i := range typ.NumField() {
			if f := typ.Field(i); f.Anonymous {
				t.Errorf("%s embeds %s; jsonKeysOf does not look inside an embedded struct", typ.Name(), f.Name)
			}
		}
	}
}
