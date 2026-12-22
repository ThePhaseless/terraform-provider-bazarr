// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	acc "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

func testAccClient() *client.Client {
	return client.NewClient(os.Getenv("BAZARR_ENDPOINT"), os.Getenv("BAZARR_API_KEY"))
}

func TestAccLanguageProfile(t *testing.T) {
	const address = "bazarr_language_profile.test"
	// Profiles made outside Terraform: one enhanced, one basic, with IDs in no order.
	const others = `[
		{"profileId": 7, "name": "Enhanced", "profileType": "enhanced", "cutoff": 9, "mustContain": ["a"], "mustNotContain": [], "originalFormat": true, "tag": "x",
		 "items": {"groups": [{"id": 9, "operator": "OR", "items": [{"id": 4, "language": "en", "hi": "False", "forced": "False", "audio_exclude": "False", "audio_only_include": "False"}]}]}},
		{"profileId": 3, "name": "Basic", "profileType": "basic", "cutoff": 8, "mustContain": [], "mustNotContain": ["b c"], "originalFormat": null,
		 "items": [{"id": 8, "language": "pl", "hi": "Excluded", "forced": "False", "audio_exclude": "True", "audio_only_include": "False"}]}
	]`
	c := testAccClient()
	var before []client.Profile
	// othersUnchanged checks that Bazarr still has the profiles made outside
	// Terraform, byte for byte, and managed ones beside them.
	othersUnchanged := func(managed int) error {
		var after []client.Profile
		if err := c.Get(t.Context(), client.ProfilesPath, &after); err != nil {
			return err
		}
		if len(before) != 2 || len(after) != len(before)+managed {
			return fmt.Errorf("Bazarr has %d profiles, want %d", len(after), len(before)+managed) //nolint:staticcheck // Bazarr is a name.
		}
		for _, want := range before {
			found := false
			for _, got := range after {
				found = found || reflect.DeepEqual(got, want)
			}
			if !found {
				return fmt.Errorf("the profile %s changed: %s", want["name"], after)
			}
		}
		return nil
	}
	unchangedBeside := func(managed int) acc.TestCheckFunc {
		return func(*terraform.State) error { return othersUnchanged(managed) }
	}
	acc.Test(t, acc.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if err := c.Post(t.Context(), client.SettingsPath, url.Values{"languages-profiles": {others}}); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(t.Context(), client.ProfilesPath, &before); err != nil {
				t.Fatal(err)
			}
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			general, err := c.GetSection(t.Context(), "general")
			if err != nil {
				return err
			}
			for _, key := range []string{"serie_default_profile", "movie_default_profile"} {
				if string(general[key]) != `""` {
					return fmt.Errorf("%s is %s after the destroy, want it empty", key, general[key])
				}
			}
			return othersUnchanged(0)
		},
		Steps: []acc.TestStep{
			{
				Config: `
resource "bazarr_language_profile" "test" {
  name      = "Typo"
  languages = [{ language = "en" }, { language = "zz" }]
}
`,
				ExpectError: regexp.MustCompile("the code zz"),
			},
			{
				PreConfig: func() {
					if err := othersUnchanged(0); err != nil {
						t.Fatal(err)
					}
				},
				Config: `
resource "bazarr_language_profile" "test" {
  name   = "Typo"
  groups = [{ languages = [{ language = "en" }, { language = "zz" }] }]
}
`,
				ExpectError: regexp.MustCompile("the code zz"),
			},
			{
				PreConfig: func() {
					if err := othersUnchanged(0); err != nil {
						t.Fatal(err)
					}
				},
				Config: `
resource "bazarr_language_profile" "test" {
  name      = "Basic"
  languages = [{ language = "pl" }, { language = "en", type = "hi", include = "audio_exclude" }, { language = "de", type = "non_hi", include = "audio_only_include" }]
  cutoff    = 2
}

resource "bazarr_general_configuration" "test" {
  serie_default_profile = bazarr_language_profile.test.id
  movie_default_profile = bazarr_language_profile.test.id
}
`,
				Check: acc.ComposeAggregateTestCheckFunc(
					acc.TestCheckResourceAttr(address, "id", "8"),
					acc.TestCheckResourceAttr(address, "languages.0.type", "normal"),
					acc.TestCheckResourceAttr(address, "languages.0.include", "always"),
					unchangedBeside(1),
				),
			},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{ResourceName: address, ImportState: true, ImportStateId: "x", ExpectError: regexp.MustCompile("Invalid Import ID")},
			{
				// The general resource is gone from the configuration, so its
				// defaults still name the profile when the destroy runs.
				Config: `
resource "bazarr_language_profile" "test" {
  name             = "Enhanced too"
  groups           = [{ languages = [{ language = "pl" }, { language = "en" }] }, { operator = "OR", languages = [{ language = "de", type = "forced" }] }]
  cutoff           = 65535
  must_contain     = ["x y"]
  must_not_contain = ["it's", "z"]
  tag              = "abc"
  original_format  = true
}
`,
				Check: acc.ComposeAggregateTestCheckFunc(
					acc.TestCheckResourceAttr(address, "id", "8"),
					acc.TestCheckResourceAttr(address, "groups.0.operator", "AND"),
					unchangedBeside(1),
				),
			},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{
				Config: `
resource "bazarr_language_profile" "test" {
  name      = "Basic again"
  languages = [{ language = "pl" }]
}
`,
				Check: acc.ComposeAggregateTestCheckFunc(
					acc.TestCheckResourceAttr(address, "must_contain.#", "0"),
					acc.TestCheckNoResourceAttr(address, "cutoff"),
					acc.TestCheckNoResourceAttr(address, "tag"),
					unchangedBeside(1),
				),
			},
		},
	})
}

// Terraform checks the configuration before it knows the values of other
// resources, here the name.
func TestUnitCutoffNamesALanguageOrGroup(t *testing.T) {
	t.Parallel()

	r := &languageProfileResource{}
	var s resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &s)
	typ, ok := s.Schema.Type().TerraformType(t.Context()).(tftypes.Object)
	if !ok {
		t.Fatal("the schema is not an object")
	}
	listOf := func(attribute string, elements ...tftypes.Value) tftypes.Value {
		return tftypes.NewValue(typ.AttributeTypes[attribute], elements)
	}
	elementOf := func(attribute string) tftypes.Type {
		list, ok := typ.AttributeTypes[attribute].(tftypes.List)
		if !ok {
			t.Fatalf("%s is not a list", attribute)
		}
		return list.ElementType
	}
	language := func(code any) tftypes.Value {
		return tftypes.NewValue(elementOf("languages"), map[string]tftypes.Value{
			"language": tftypes.NewValue(tftypes.String, code), "type": tftypes.NewValue(tftypes.String, nil), "include": tftypes.NewValue(tftypes.String, nil),
		})
	}
	group := tftypes.NewValue(elementOf("groups"), map[string]tftypes.Value{
		"operator": tftypes.NewValue(tftypes.String, nil), "languages": listOf("languages", language("en"), language("pl")),
	})
	for name, tt := range map[string]struct {
		attribute string
		items     tftypes.Value
		cutoff    any
		valid     bool
	}{
		"last language":         {"languages", listOf("languages", language("en"), language("pl")), 2, true},
		"past the languages":    {"languages", listOf("languages", language("en"), language("pl")), 3, false},
		"any":                   {"languages", listOf("languages", language("en")), anyCutoff, true},
		"none":                  {"languages", listOf("languages", language("en")), nil, true},
		"unknown cutoff":        {"languages", listOf("languages", language("en")), tftypes.UnknownValue, true},
		"unknown list":          {"languages", tftypes.NewValue(typ.AttributeTypes["languages"], tftypes.UnknownValue), 9, true},
		"unknown language":      {"languages", listOf("languages", language(tftypes.UnknownValue)), 1, true},
		"past unknown language": {"languages", listOf("languages", language(tftypes.UnknownValue)), 2, false},
		"past the groups":       {"groups", listOf("groups", group), 2, false},
	} {
		values := map[string]tftypes.Value{}
		for attribute, attributeType := range typ.AttributeTypes {
			values[attribute] = tftypes.NewValue(attributeType, nil)
		}
		values["name"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
		values[tt.attribute] = tt.items
		values["cutoff"] = tftypes.NewValue(tftypes.Number, tt.cutoff)
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s.Schema, Raw: tftypes.NewValue(typ, values)}}, &resp)
		if tt.valid == resp.Diagnostics.HasError() {
			t.Errorf("%s: diagnostics = %v, want valid = %t", name, resp.Diagnostics, tt.valid)
		}
	}
}

// profileServer has one basic profile, called 8, which both defaults name, and
// the language en. It adds each POST to forms, and drops the changes to the
// profiles or to the defaults when told to.
func profileServer(t *testing.T, forms *[]url.Values, dropProfiles, dropDefaults bool) *languageProfileResource {
	t.Helper()

	profiles := `[{"profileId": 8, "name": "A", "cutoff": null, "profileType": "basic", "items": [], "mustContain": [], "mustNotContain": [], "originalFormat": 0, "tag": null, "later": 1}]`
	general := `{"serie_default_profile": 8, "MOVIE_DEFAULT_PROFILE": "8"}`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			*forms = append(*forms, r.PostForm)
			if r.PostForm.Has("languages-profiles") && !dropProfiles {
				profiles = r.PostForm.Get("languages-profiles")
			}
			if r.PostForm.Has("settings-general-serie_default_profile") && !dropDefaults {
				general = `{"serie_default_profile": "", "movie_default_profile": ""}`
			}
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == client.ProfilesPath:
			fmt.Fprint(w, profiles)
		case r.URL.Path == client.LanguagesPath:
			fmt.Fprint(w, `[{"code2": "en", "enabled": false}]`)
		default:
			fmt.Fprintf(w, `{"general": %s}`, general)
		}
	}))
	t.Cleanup(s.Close)
	return &languageProfileResource{client: client.NewClient(s.URL, "key")}
}

// profileState returns a state that holds data.
func profileState(t *testing.T, data languageProfileModel) tfsdk.State {
	t.Helper()

	var s resource.SchemaResponse
	(&languageProfileResource{}).Schema(t.Context(), resource.SchemaRequest{}, &s)
	state := tfsdk.State{Schema: s.Schema, Raw: tftypes.NewValue(s.Schema.Type().TerraformType(t.Context()), nil)}
	if diags := state.Set(t.Context(), data); diags.HasError() {
		t.Fatal(diags)
	}
	return state
}

func TestUnitLanguageProfileDelete(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		dropProfiles, dropDefaults bool
		posts                      int
		want                       string
	}{
		"kept":             {false, false, 2, ""},
		"delete ignored":   {true, false, 2, "still there after the delete"},
		"defaults ignored": {false, true, 1, "still names language profile 8"},
	} {
		var forms []url.Values
		r := profileServer(t, &forms, tt.dropProfiles, tt.dropDefaults)
		var resp resource.DeleteResponse
		r.Delete(t.Context(), resource.DeleteRequest{State: profileState(t, languageProfileModel{ID: types.Int64Value(8)})}, &resp)
		if tt.want == "" && resp.Diagnostics.HasError() || tt.want != "" && !strings.Contains(fmt.Sprint(resp.Diagnostics), tt.want) {
			t.Errorf("%s: diagnostics = %v, want %q", name, resp.Diagnostics, tt.want)
		}
		if len(forms) != tt.posts {
			t.Fatalf("%s: forms = %v, want %d", name, forms, tt.posts)
		}
		if want := (url.Values{"settings-general-serie_default_profile": {""}, "settings-general-movie_default_profile": {""}}); !reflect.DeepEqual(forms[0], want) {
			t.Errorf("%s: the first form is %v, want %v", name, forms[0], want)
		}
		if tt.posts == 2 && forms[1].Get("languages-profiles") != "[]" {
			t.Errorf("%s: the second form is %v, want no profiles", name, forms[1])
		}
	}
}

func TestUnitLanguageProfileWrite(t *testing.T) {
	t.Parallel()

	data := func(id types.Int64) languageProfileModel {
		return languageProfileModel{ID: id, Name: "B", Languages: []profileLanguageModel{{"en", "normal", "always"}}, MustContain: []string{}, MustNotContain: []string{}}
	}
	for name, tt := range map[string]struct {
		id    types.Int64
		drop  bool
		saved int64 // the ID in state afterwards
	}{
		"create":         {types.Int64Unknown(), false, 9},
		"create ignored": {types.Int64Unknown(), true, 9},
		"update":         {types.Int64Value(8), false, 8},
		"update ignored": {types.Int64Value(8), true, 0},
	} {
		var forms []url.Values
		r := profileServer(t, &forms, tt.drop, false)
		plan := profileState(t, data(tt.id))
		state := tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Schema.Type().TerraformType(t.Context()), nil)}
		var resp resource.CreateResponse
		r.write(t.Context(), tfsdk.Plan(plan), &state, &resp.Diagnostics)
		if tt.drop != strings.Contains(fmt.Sprint(resp.Diagnostics), "does not hold the new values") || tt.drop != resp.Diagnostics.HasError() {
			t.Errorf("%s: diagnostics = %v", name, resp.Diagnostics)
		}
		var id types.Int64
		if !state.Raw.IsNull() {
			state.GetAttribute(t.Context(), path.Root("id"), &id)
		}
		if id.ValueInt64() != tt.saved {
			t.Errorf("%s: the state holds ID %s, want %d", name, id, tt.saved)
		}
		var sent []client.Profile
		if len(forms) != 1 || json.Unmarshal([]byte(forms[0].Get("languages-profiles")), &sent) != nil {
			t.Fatalf("%s: forms = %v", name, forms)
		}
		// Bazarr's own profile, changed or not, keeps the field nobody knows.
		if string(sent[0]["later"]) != "1" {
			t.Errorf("%s: sent %s, want the unknown field kept", name, forms[0])
		}
	}
}

func TestUnitCutoffIsReadAsAPosition(t *testing.T) {
	t.Parallel()

	for id, want := range map[int64]int64{5: 1, 1: 2, anyCutoff: anyCutoff, 2: 0} {
		p := apiProfile{Type: "basic", Cutoff: &id, Items: []apiLanguage{{ID: 5}, {ID: 1}}}
		if got := types.Int64PointerValue(p.toModel().Cutoff); got.ValueInt64() != want || got.IsNull() != (want == 0) {
			t.Errorf("cutoff %d is read as %s, want %d", id, got, want)
		}
	}
}
