// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// samples holds the two values TestAccEverySetting gives a setting whose type
// does not tell what Bazarr accepts. Any other string takes "one", then "two".
var samples = map[string][2]string{
	"general.allowed_hosts":         {`["*"]`, `[]`},
	"general.trusted_proxy":         {`["10.0.0.0/8"]`, `[]`},
	"general.ip":                    {`"127.0.0.1"`, `"*"`},
	"general.port":                  {`6768`, `6767`},
	"general.base_url":              {`"/bazarr"`, `""`},
	"general.serie_default_profile": {`"1"`, `""`},
	"general.movie_default_profile": {`"1"`, `""`},
	"general.language_equals":       {`["spl:spa", "zht@hi:zho"]`, `[]`},
	"general.subzero_mods":          {`["common", "color(name=red)"]`, `["emoji", "color(name=dark-blue)"]`},
	"proxy.port":                    {`"8080"`, `""`},
	"auth.type":                     {`"form"`, `""`},
	"auth.oidc_client_secret_file":  {`"/one"`, `""`},
	"whisperai.endpoint":            {`"http://127.0.0.1:1"`, `"http://127.0.0.1:2"`},
}

func sample(key string, s setting, n int) string {
	if values, ok := samples[key]; ok {
		return values[n]
	}
	quote := func(v any) string {
		if s.Type == "int" || s.Type == "float" {
			return fmt.Sprint(v)
		}
		return fmt.Sprintf("%q", v)
	}
	switch {
	case s.Type == "bool":
		return fmt.Sprint(n == 0)
	case s.Known != nil:
		return []string{"[" + quote(s.Known[0]) + "]", "[]"}[n]
	case s.Type == "set":
		return []string{`["one", "two"]`, "[]"}[n]
	case s.Type == "mappings":
		return []string{`[{ from = "/z", to = "/one" }, { from = "/a b", to = "/two" }]`, "[]"}[n]
	case s.Values != nil:
		return quote(s.Values[len(s.Values)-1-n])
	case s.Type == "int" || s.Type == "float":
		lowest := int64(1)
		if s.Min != nil {
			lowest = *s.Min
		}
		return fmt.Sprint(lowest + int64(n))
	}
	return quote([]string{"one", "two"}[n])
}

// TestAccEverySetting changes every setting twice, so a setting a new Bazarr
// adds is tested without a test of its own.
func TestAccEverySetting(t *testing.T) {
	sections, err := readSections()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(sections)) {
		t.Run(name, func(t *testing.T) {
			address := "bazarr_" + name + "_configuration.test"
			config := func(n int) string {
				var b strings.Builder
				fmt.Fprintf(&b, "resource \"bazarr_%s_configuration\" \"test\" {\n", name)
				for _, key := range slices.Sorted(maps.Keys(sections[name].Settings)) {
					fmt.Fprintf(&b, "  %s = %s\n", strings.ReplaceAll(key, ".", "_"), sample(name+"."+key, sections[name].Settings[key], n))
				}
				return b.String() + "}\n"
			}
			// Import needs an attribute that is no collection to match on.
			var identifier string
			for key, s := range sections[name].Settings {
				if s.Type != "set" && s.Type != "mappings" && key != "password" {
					identifier = strings.ReplaceAll(key, ".", "_")
				}
			}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: config(0)},
					{
						ResourceName: address, ImportState: true, ImportStateId: name, ImportStateVerify: true,
						ImportStateVerifyIdentifierAttribute: identifier, ImportStateVerifyIgnore: map[bool][]string{true: {"password"}}[name == "auth"],
					},
					{Config: config(1)},
				},
			})
		})
	}
}

func TestUnitEverySettingHasASchema(t *testing.T) {
	t.Parallel()

	sections, err := readSections()
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range sections {
		r := newSectionResource(name, s) // panics on a type it does not know
		if len(r.schema.Attributes) != len(s.Settings) {
			t.Errorf("%s has %d attributes for %d settings", name, len(r.schema.Attributes), len(s.Settings))
		}
		for key, setting := range s.Settings {
			if setting.Sensitive && setting.Values != nil {
				t.Errorf("%s.%s is sensitive, but the validator of its values prints a value it refuses", name, key)
			}
		}
	}
}

func TestUnitUnknownNameWarns(t *testing.T) {
	t.Parallel()

	diags := validate(t, "bazarr_general_configuration", "enabled_providers", stringSet("subvault", "nosuchprovider"))
	if len(diags) != 1 || diags[0].Severity != tfprotov6.DiagnosticSeverityWarning || !strings.Contains(diags[0].Detail, "nosuchprovider") {
		t.Errorf("diagnostics = %v, want one warning that names nosuchprovider", diags)
	}
}

func TestUnitIsHashOf(t *testing.T) {
	t.Parallel()

	// PBKDF2-HMAC-SHA256 of "password" with the salt "salt" and one iteration.
	hash := tftypes.NewValue(tftypes.String, "pbkdf2:sha256:1$salt$120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b")
	for _, tt := range []struct {
		stored   tftypes.Value
		password any
		want     bool
	}{
		{hash, "password", true},
		{hash, "another", false},
		{hash, nil, false},
		{hash, tftypes.UnknownValue, false},
		{tftypes.NewValue(tftypes.String, ""), "password", false},
		{tftypes.NewValue(tftypes.String, "pbkdf2:sha256:x$salt$00"), "password", false},
	} {
		if got := isHashOf(tt.stored, tftypes.NewValue(tftypes.String, tt.password)); got != tt.want {
			t.Errorf("isHashOf(%s, %v) = %t, want %t", tt.stored, tt.password, got, tt.want)
		}
	}
}
