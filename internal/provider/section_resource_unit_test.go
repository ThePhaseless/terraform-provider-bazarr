// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

// server answers a GET with the state of section that belongs to the number of
// forms it got, the last one from then on, and adds each POST to forms.
func server(t *testing.T, section string, forms *[]url.Values, states ...string) *httptest.Server {
	t.Helper()

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			*forms = append(*forms, r.PostForm)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprintf(w, `{%q: %s}`, section, states[min(len(*forms), len(states)-1)])
	}))
	t.Cleanup(s.Close)
	return s
}

// create creates the resource of section name on the server at address, with
// only the attributes in configured.
func create(t *testing.T, address, name string, s section, configured map[string]tftypes.Value) resource.CreateResponse {
	t.Helper()

	r := newSectionResource(name, s)
	r.client = client.NewClient(address, "key")
	typ := r.schema.Type().TerraformType(t.Context())
	config, plan := map[string]tftypes.Value{}, map[string]tftypes.Value{}
	for attribute, a := range r.schema.Attributes {
		if value, ok := configured[attribute]; ok {
			config[attribute], plan[attribute] = value, value
			continue
		}
		config[attribute] = tftypes.NewValue(a.GetType().TerraformType(t.Context()), nil)
		plan[attribute] = tftypes.NewValue(a.GetType().TerraformType(t.Context()), tftypes.UnknownValue)
	}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: r.schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(t.Context(), resource.CreateRequest{
		Config: tfsdk.Config{Schema: r.schema, Raw: tftypes.NewValue(typ, config)},
		Plan:   tfsdk.Plan{Schema: r.schema, Raw: tftypes.NewValue(typ, plan)},
	}, &resp)
	return resp
}

// login returns the opensubtitlescom section with username and password.
func login(username, password string) string {
	return fmt.Sprintf(`{"username": %q, "password": %q, "use_hash": true, "include_ai_translated": false, "include_machine_translated": false}`, username, password)
}

// createLogin creates the opensubtitlescom resource with password and no
// username against a server that holds before until it gets a form and after
// from then on, and returns the response and the forms the server got.
func createLogin(t *testing.T, before, after, password string) (resource.CreateResponse, []url.Values) {
	t.Helper()

	sections, err := readSections()
	if err != nil {
		t.Fatal(err)
	}
	var forms []url.Values
	resp := create(t, server(t, "opensubtitlescom", &forms, before, after).URL, "opensubtitlescom", sections["opensubtitlescom"],
		map[string]tftypes.Value{"password": tftypes.NewValue(tftypes.String, password)})
	return resp, forms
}

func TestUnitWriteSendsOnlyConfiguredSettings(t *testing.T) {
	t.Parallel()

	resp, forms := createLogin(t, login("kept", "old"), login("kept", "secret"), "secret")
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if want := []url.Values{{"settings-opensubtitlescom-password": {"secret"}}}; !reflect.DeepEqual(forms, want) {
		t.Errorf("forms = %v, want %v", forms, want)
	}
	var state map[string]tftypes.Value
	if err := resp.State.Raw.As(&state); err != nil {
		t.Fatal(err)
	}
	if want := tftypes.NewValue(tftypes.String, "kept"); !state["username"].Equal(want) {
		t.Errorf("username = %s, want the value Bazarr has", state["username"])
	}
}

func TestUnitWriteSendsNothingBazarrAlreadyHas(t *testing.T) {
	t.Parallel()

	resp, forms := createLogin(t, login("kept", "secret"), "", "secret")
	if resp.Diagnostics.HasError() || resp.State.Raw.IsNull() {
		t.Errorf("diagnostics = %v with state %s, want a state", resp.Diagnostics, resp.State.Raw)
	}
	if len(forms) != 0 {
		t.Errorf("forms = %v, want none", forms)
	}
}

func TestUnitWriteRefusesASettingBazarrLacks(t *testing.T) {
	t.Parallel()

	resp, forms := createLogin(t, `{"password": "old", "use_hash": true, "include_ai_translated": false, "include_machine_translated": false}`, "", "secret")
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "opensubtitlescom.username") {
		t.Errorf("diagnostics = %v, want the missing setting named", resp.Diagnostics)
	}
	if len(forms) != 0 {
		t.Errorf("wrote %v before the check", forms)
	}
}

func TestUnitWriteReportsAChangedValueWithoutShowingIt(t *testing.T) {
	t.Parallel()

	resp, _ := createLogin(t, login("", "stored-secret"), login("", "stored-secret"), "configured-secret")
	if !resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
		t.Fatalf("diagnostics = %v with state %s, want an error and no state", resp.Diagnostics, resp.State.Raw)
	}
	d := resp.Diagnostics.Errors()[0]
	if d.Summary() != "Bazarr Changed the Value" || !strings.Contains(d.Detail(), "opensubtitlescom.password") || !strings.Contains(d.Detail(), "DYNACONF_") {
		t.Errorf("error = %s: %s", d.Summary(), d.Detail())
	}
	if text := d.Summary() + d.Detail(); strings.Contains(text, "configured-secret") || strings.Contains(text, "stored-secret") {
		t.Errorf("the error shows a secret: %s", text)
	}
}

func TestUnitWriteReportsARejectedValueWithoutShowingIt(t *testing.T) {
	t.Parallel()

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Error(w, `"test.password must is_type_of <class 'str'> but it is configured-secret in env main"`, http.StatusNotAcceptable)
			return
		}
		fmt.Fprint(w, `{"test": {"password": ""}}`)
	}))
	defer s.Close()
	resp := create(t, s.URL, "test", section{Settings: map[string]setting{"password": {Type: "string", Sensitive: true}}},
		map[string]tftypes.Value{"password": tftypes.NewValue(tftypes.String, "configured-secret")})
	if !resp.Diagnostics.HasError() {
		t.Fatal("no error for a rejected value")
	}
	if detail := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(detail, "must is_type_of") || strings.Contains(detail, "configured-secret") {
		t.Errorf("error = %s, want Bazarr's reason without the value", detail)
	}
}

func TestUnitWriteSendsNoneForAnEmptyEnum(t *testing.T) {
	t.Parallel()

	var forms []url.Values
	resp := create(t, server(t, "proxy", &forms, `{"type": "http"}`, `{"type": null}`).URL, "proxy",
		section{Settings: map[string]setting{"type": {Type: "string", Values: []any{"", "http"}}}},
		map[string]tftypes.Value{"type": tftypes.NewValue(tftypes.String, "")})
	if resp.Diagnostics.HasError() {
		t.Error(resp.Diagnostics)
	}
	if want := []url.Values{{"settings-proxy-type": {"None"}}}; !reflect.DeepEqual(forms, want) {
		t.Errorf("forms = %v, want %v", forms, want)
	}
}

// Bazarr leaves a stray "color" behind when it replaces a color in one request,
// and stores a mod twice when it is turned on again.
func TestUnitWriteRemovesSubzeroModsFirst(t *testing.T) {
	t.Parallel()

	var forms []url.Values
	resp := create(t, server(t, "general", &forms, `{"subzero_mods": ["common", "emoji", "color(name=red)"]}`, `{"subzero_mods": ["common"]}`, `{"subzero_mods": ["common", "color(name=blue)", "OCR_fixes"]}`).URL, "general",
		section{Settings: map[string]setting{"subzero_mods": {Type: "set"}}},
		map[string]tftypes.Value{"subzero_mods": stringSet("common", "color(name=blue)", "OCR_fixes")})
	if resp.Diagnostics.HasError() {
		t.Error(resp.Diagnostics)
	}
	want := []url.Values{
		{"subzero-emoji": {"false"}, "subzero-color": {""}},
		{"subzero-OCR_fixes": {"true"}, "subzero-color": {"color(name=blue)"}},
	}
	if !reflect.DeepEqual(forms, want) {
		t.Errorf("forms = %v, want %v", forms, want)
	}
}

// A setting pinned by a DYNACONF_ variable comes back in capitals.
func TestUnitReadFindsKeysInCapitals(t *testing.T) {
	t.Parallel()

	var forms []url.Values
	resp := create(t, server(t, "subsync", &forms, `{"ENGINE": "lapse", "CHECKER": {"BLACKLISTED_PROVIDERS": ["addic7ed"], "blacklisted_languages": []}}`).URL, "subsync",
		section{Settings: map[string]setting{"engine": {Type: "string"}, "checker.blacklisted_providers": {Type: "set"}}}, nil)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var state map[string]tftypes.Value
	if err := resp.State.Raw.As(&state); err != nil {
		t.Fatal(err)
	}
	if want := tftypes.NewValue(tftypes.String, "lapse"); !state["engine"].Equal(want) {
		t.Errorf("engine = %s, want %s", state["engine"], want)
	}
	if want := stringSet("addic7ed"); !state["checker_blacklisted_providers"].Equal(want) {
		t.Errorf("checker_blacklisted_providers = %s, want %s", state["checker_blacklisted_providers"], want)
	}
}

// stringSet returns a set of strings, each a string, nil or unknown.
func stringSet(elements ...any) tftypes.Value {
	values := make([]tftypes.Value, len(elements))
	for i, element := range elements {
		values[i] = tftypes.NewValue(tftypes.String, element)
	}
	return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, values)
}

func TestUnitReadTakesNumbersAndNullAsStrings(t *testing.T) {
	t.Parallel()

	pair := func(from, to string) tftypes.Value {
		return tftypes.NewValue(mappingType, map[string]tftypes.Value{"from": tftypes.NewValue(tftypes.String, from), "to": tftypes.NewValue(tftypes.String, to)})
	}
	mappings := tftypes.List{ElementType: mappingType}
	for _, tt := range []struct {
		raw  string
		want tftypes.Value
	}{
		{`3`, tftypes.NewValue(tftypes.String, "3")},
		{`null`, tftypes.NewValue(tftypes.String, "")},
		{`[2023, "a", null, "a"]`, stringSet("2023", "a", "")},
		{`null`, stringSet()},
		{`"common,OCR_fixes"`, stringSet("common", "OCR_fixes")}, // subzero_mods pinned by a DYNACONF_ variable
		{`""`, stringSet()},
		{`[["/a", 5], [null, "/b"], [""]]`, tftypes.NewValue(mappings, []tftypes.Value{pair("/a", "5"), pair("", "/b"), pair("", "")})},
	} {
		got, err := fromJSON(tt.want.Type(), json.RawMessage(tt.raw))
		if err != nil || !got.Equal(tt.want) {
			t.Errorf("%s = %s, %v, want %s", tt.raw, got, err, tt.want)
		}
	}
}

// validate returns the errors of planning resourceType with only attribute set.
func validate(t *testing.T, resourceType, attribute string, value tftypes.Value) []*tfprotov6.Diagnostic {
	t.Helper()

	srv, err := testAccProtoV6ProviderFactories["bazarr"]()
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := srv.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	typ, ok := schemas.ResourceSchemas[resourceType].ValueType().(tftypes.Object)
	if !ok {
		t.Fatalf("%s is not an object", resourceType)
	}
	values := map[string]tftypes.Value{}
	for name, attributeType := range typ.AttributeTypes {
		values[name] = tftypes.NewValue(attributeType, nil)
	}
	values[attribute] = value
	config, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, values))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.ValidateResourceConfig(t.Context(), &tfprotov6.ValidateResourceConfigRequest{TypeName: resourceType, Config: &config})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Diagnostics
}

func TestUnitCredentialsAreCheckedWithoutShowingThem(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"username", "password"} {
		for value, valid := range map[string]bool{
			"": true, "user": true, "0099": true, "@home1": true, "@Home &": true, "a @format x": true, "True": true,
			"true": false, "false": false, "None": false, "null": false, "undefined": false,
			"@": false, "@format x": false, "@correcthorsebattery": false,
		} {
			diags := validate(t, "bazarr_opensubtitlescom_configuration", name, tftypes.NewValue(tftypes.String, value))
			if valid != (len(diags) == 0) {
				t.Errorf("%s %q: diagnostics = %v, want valid = %t", name, value, diags, valid)
			}
			for _, d := range diags {
				if !strings.Contains(d.Detail, name) {
					t.Errorf("%s %q: the error does not name the attribute: %s", name, value, d.Detail)
				}
				// The message lists the reserved words and "@format" itself.
				if strings.HasPrefix(value, "@") && len(value) > 1 && strings.Contains(d.Summary+d.Detail, value) {
					t.Errorf("%s: the error shows the value: %s", name, d.Detail)
				}
				if strings.Contains(d.Detail, "got:") {
					t.Errorf("%s: the error shows the value: %s", name, d.Detail)
				}
			}
		}
	}
	for _, value := range []any{nil, tftypes.UnknownValue} {
		if diags := validate(t, "bazarr_opensubtitlescom_configuration", "password", tftypes.NewValue(tftypes.String, value)); len(diags) != 0 {
			t.Errorf("password %v: %v", value, diags)
		}
	}
}

func TestUnitEnabledProvidersRejectsWhatBazarrReadsAsEmpty(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		element any
		valid   bool
	}{
		{"subvault", true},
		{tftypes.UnknownValue, true},
		{nil, false},
		{"null", false},
		{"undefined", false},
	} {
		set := tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{tftypes.NewValue(tftypes.String, tt.element)})
		if diags := validate(t, "bazarr_general_configuration", "enabled_providers", set); tt.valid != (len(diags) == 0) {
			t.Errorf("%v: diagnostics = %v, want valid = %t", tt.element, diags, tt.valid)
		}
	}
}

func TestUnitSensitiveSetsAreCheckedWithoutShowingThem(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		element any
		valid   bool
	}{
		{"key", true},
		{tftypes.UnknownValue, true},
		{nil, false},
		{"", false},
		{"null", false},
		{"@format secretvalue", false},
	} {
		diags := validate(t, "bazarr_translator_configuration", "gemini_keys", stringSet("first", tt.element))
		if tt.valid != (len(diags) == 0) {
			t.Errorf("%v: diagnostics = %v, want valid = %t", tt.element, diags, tt.valid)
		}
		for _, d := range diags {
			if text := d.Summary + d.Detail + d.Attribute.String(); !strings.Contains(text, "gemini_keys") || strings.Contains(text, "secretvalue") {
				t.Errorf("%v: the error does not name the attribute or shows the value: %s", tt.element, text)
			}
		}
	}
}

func TestUnitPathMappingsAreChecked(t *testing.T) {
	t.Parallel()

	for value, valid := range map[string]bool{"/a b": true, "@format {x}": false, "": false, "/a,b": false} {
		for _, side := range []string{"from", "to"} {
			pair := map[string]tftypes.Value{"from": tftypes.NewValue(tftypes.String, "/ok"), "to": tftypes.NewValue(tftypes.String, "/ok")}
			pair[side] = tftypes.NewValue(tftypes.String, value)
			list := tftypes.NewValue(tftypes.List{ElementType: mappingType}, []tftypes.Value{tftypes.NewValue(mappingType, pair)})
			if diags := validate(t, "bazarr_general_configuration", "path_mappings", list); valid != (len(diags) == 0) {
				t.Errorf("%s %q: diagnostics = %v, want valid = %t", side, value, diags, valid)
			}
		}
	}
}
