// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &sectionResource{}
	_ resource.ResourceWithImportState = &sectionResource{}
)

// sectionResource manages one section of the Bazarr settings.
type sectionResource struct {
	section  string
	settings map[string]setting // by attribute
	schema   schema.Schema
	client   *client.Client
}

func (r *sectionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.section + "_configuration"
}

func (r *sectionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.schema
}

func (r *sectionResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	// ProviderData is nil until the provider is configured.
	r.client, _ = req.ProviderData.(*client.Client)
}

func (r *sectionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Config, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *sectionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	r.read(ctx, req.State.Raw, &resp.State, &resp.Diagnostics)
}

func (r *sectionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Config, req.Plan, &resp.State, &resp.Diagnostics)
}

// Delete leaves the settings as they are: Bazarr always has every section.
func (r *sectionResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

// ImportState ignores the import ID, since Bazarr has one of each section.
func (r *sectionResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	r.read(ctx, resp.State.Raw, &resp.State, &resp.Diagnostics)
}

func (r *sectionResource) read(ctx context.Context, prior tftypes.Value, state *tfsdk.State, diags *diag.Diagnostics) {
	var known map[string]tftypes.Value
	if err := prior.As(&known); err != nil {
		diags.AddError("Error Reading State", err.Error())
		return
	}
	stored, err := r.stored(ctx, known)
	if err != nil {
		diags.AddError("Error Reading Bazarr Settings", err.Error())
		return
	}
	state.Raw = tftypes.NewValue(r.schema.Type().TerraformType(ctx), stored)
}

// write sends the configured settings that differ from what Bazarr has. The
// rest keep their value, and Bazarr restarts nothing for a setting it already has.
func (r *sectionResource) write(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var configured, planned map[string]tftypes.Value
	if err := errors.Join(config.Raw.As(&configured), plan.Raw.As(&planned)); err != nil {
		diags.AddError("Error Reading Configuration", err.Error())
		return
	}
	maps.DeleteFunc(configured, func(_ string, value tftypes.Value) bool { return value.IsNull() })

	// Bazarr stores a key it does not know without complaint. This read fails
	// when one is missing, before anything is written.
	stored, err := r.stored(ctx, configured)
	if err != nil {
		diags.AddError("Error Reading Bazarr Settings", err.Error())
		return
	}
	removed, form := url.Values{}, url.Values{}
	for name, value := range configured {
		if value.Equal(stored[name]) {
			continue
		}
		fields, err := formValues(value)
		if err != nil {
			diags.AddAttributeError(path.Root(name), "Error Reading Configuration", err.Error())
			return
		}
		switch setting := r.settings[name]; {
		case setting.key == "subzero_mods":
			current, err := formValues(stored[name])
			if err != nil {
				diags.AddAttributeError(path.Root(name), "Error Reading Bazarr Settings", err.Error())
				return
			}
			// Bazarr leaves a stray "color" behind when it replaces one color
			// with another, so the old mods go in a request of their own.
			setMods(removed, current, fields, false)
			setMods(form, fields, current, true)
		case fields[0] == "" && slices.Contains(setting.Values, any("")):
			form.Set(r.field(name), "None")
		default:
			form[r.field(name)] = fields
		}
	}
	for _, form := range []url.Values{removed, form} {
		if len(form) == 0 {
			continue
		}
		if err := r.client.Post(ctx, client.SettingsPath, form); err != nil {
			diags.AddError("Error Updating Bazarr Settings", err.Error())
			return
		}
		if stored, err = r.stored(ctx, configured); err != nil {
			diags.AddError("Error Reading Bazarr Settings", err.Error())
			return
		}
	}
	for name, value := range configured {
		if !value.Equal(stored[name]) {
			// The value may be a secret, so the message leaves it out.
			diags.AddAttributeError(path.Root(name), "Bazarr Changed the Value",
				fmt.Sprintf("Bazarr accepted %s.%s but stored a different value. It turns form values that look like a number into one, so 007 becomes 7, and an environment variable that starts with DYNACONF_ overrides the setting. Choose a value Bazarr keeps as it is, or remove the variable.", r.section, r.settings[name].key))
		}
	}
	if diags.HasError() {
		return
	}
	// A setting left out may have changed in Bazarr since the plan. Terraform
	// takes only the planned value here; the next refresh shows the change.
	for name, value := range planned {
		if value.IsFullyKnown() {
			stored[name] = value
		}
	}
	state.Raw = tftypes.NewValue(r.schema.Type().TerraformType(ctx), stored)
}

// field returns the form field of the attribute called name.
func (r *sectionResource) field(name string) string {
	return "settings-" + r.section + "-" + strings.ReplaceAll(r.settings[name].key, ".", "-")
}

// setMods adds a field to form for each subzero mod in mods that others lacks.
func setMods(form url.Values, mods, others []string, on bool) {
	for _, mod := range mods {
		switch {
		case mod == "" || slices.Contains(others, mod):
		case !strings.HasPrefix(mod, "color("):
			form.Set("subzero-"+mod, strconv.FormatBool(on))
		case on:
			form.Set("subzero-color", mod)
		default:
			form.Set("subzero-color", "")
		}
	}
}

// stored returns the value Bazarr holds for each attribute. known holds the
// values Terraform has, by attribute.
func (r *sectionResource) stored(ctx context.Context, known map[string]tftypes.Value) (map[string]tftypes.Value, error) {
	section, err := r.client.GetSection(ctx, r.section)
	if err != nil {
		return nil, err
	}
	values := map[string]tftypes.Value{}
	for name, attribute := range r.schema.Attributes {
		key := r.settings[name].key
		raw, ok := lookup(section, key)
		if !ok {
			return nil, fmt.Errorf("this Bazarr has no setting %s.%s; use a provider release that supports its version", r.section, key)
		}
		if values[name], err = fromJSON(attribute.GetType().TerraformType(ctx), raw); err != nil {
			return nil, fmt.Errorf("reading %s.%s: %w", r.section, key, err)
		}
		if r.section == "auth" && key == "password" && isHashOf(values[name], known[name]) {
			values[name] = known[name]
		}
	}
	return values, nil
}

// lookup returns the setting called key, which names a nested one with a dot.
// A setting pinned by an environment variable comes back in capitals, sometimes
// beside a lowercase key with the same value.
func lookup(section map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	outer, inner, nested := strings.Cut(key, ".")
	for name, raw := range section {
		if !strings.EqualFold(name, outer) {
			continue
		}
		if !nested {
			return raw, true
		}
		var values map[string]json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, false
		}
		return lookup(values, inner)
	}
	return nil, false
}

// isHashOf reports whether stored is the hash Bazarr made of password, such as
// pbkdf2:sha256:600000$salt$hash.
func isHashOf(stored, password tftypes.Value) bool {
	var hash, plain string
	if stored.As(&hash) != nil || password.IsNull() || !password.IsKnown() || password.As(&plain) != nil {
		return false
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 3 {
		return false
	}
	iterations, err := strconv.Atoi(strings.TrimPrefix(parts[0], "pbkdf2:sha256:"))
	if err != nil {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, plain, []byte(parts[1]), iterations, sha256.Size)
	return err == nil && hex.EncodeToString(key) == parts[2]
}

// fromJSON reads raw as typ: a string, bool, number, set of strings or list of
// path mappings.
func fromJSON(typ tftypes.Type, raw json.RawMessage) (tftypes.Value, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return tftypes.Value{}, err
	}
	switch {
	case typ.Is(tftypes.String):
		switch v := value.(type) {
		case nil:
			return tftypes.NewValue(typ, ""), nil // Bazarr's None
		case string:
			return tftypes.NewValue(typ, v), nil
		case json.Number: // Bazarr turned a string of digits into a number
			return tftypes.NewValue(typ, v.String()), nil
		}
	case typ.Is(tftypes.Bool):
		if v, ok := value.(bool); ok {
			return tftypes.NewValue(typ, v), nil
		}
	case typ.Is(tftypes.Number):
		if v, ok := value.(json.Number); ok {
			n, err := parseNumber(v.String())
			return tftypes.NewValue(typ, n), err
		}
	case typ.Is(tftypes.Set{}):
		if v, ok := value.(string); ok { // subzero_mods pinned by an environment variable
			var err error
			if raw, err = json.Marshal(strings.FieldsFunc(v, func(r rune) bool { return r == ',' })); err != nil {
				return tftypes.Value{}, err
			}
		}
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			return tftypes.Value{}, err
		}
		elements := []tftypes.Value{}
		for _, item := range list {
			element, err := fromJSON(tftypes.String, item)
			if err != nil {
				return tftypes.Value{}, err
			}
			if !slices.ContainsFunc(elements, element.Equal) {
				elements = append(elements, element)
			}
		}
		return tftypes.NewValue(typ, elements), nil
	default:
		var pairs [][]json.RawMessage
		if err := json.Unmarshal(raw, &pairs); err != nil {
			return tftypes.Value{}, err
		}
		elements := []tftypes.Value{}
		for _, pair := range pairs {
			pair = append(pair, emptyString, emptyString) // the UI saves a row left empty as [""]
			from, fromErr := fromJSON(tftypes.String, pair[0])
			to, toErr := fromJSON(tftypes.String, pair[1])
			if err := errors.Join(fromErr, toErr); err != nil {
				return tftypes.Value{}, err
			}
			elements = append(elements, tftypes.NewValue(mappingType, map[string]tftypes.Value{"from": from, "to": to}))
		}
		return tftypes.NewValue(typ, elements), nil
	}
	return tftypes.Value{}, fmt.Errorf("got a %T for a %s", value, typ)
}

var emptyString = json.RawMessage(`""`)

var mappingType = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"from": tftypes.String, "to": tftypes.String}}

// formValues returns value, of a type fromJSON reads, as the fields of a
// Bazarr settings form. A set or list repeats the field.
func formValues(value tftypes.Value) ([]string, error) {
	switch {
	case value.Type().Is(tftypes.String):
		var s string
		err := value.As(&s)
		return []string{s}, err
	case value.Type().Is(tftypes.Bool):
		var b bool
		err := value.As(&b)
		return []string{strconv.FormatBool(b)}, err
	case value.Type().Is(tftypes.Number):
		var n big.Float
		err := value.As(&n)
		return []string{n.Text('f', -1)}, err
	case value.Type().Is(mappingType):
		var pair map[string]tftypes.Value
		if err := value.As(&pair); err != nil {
			return nil, err
		}
		from, err := formValues(pair["from"])
		if err != nil {
			return nil, err
		}
		to, err := formValues(pair["to"])
		if err != nil {
			return nil, err
		}
		return []string{from[0] + "," + to[0]}, nil
	default:
		var elements []tftypes.Value
		if err := value.As(&elements); err != nil {
			return nil, err
		}
		if len(elements) == 0 {
			return []string{""}, nil // one empty field clears the list
		}
		var list []string
		for _, element := range elements {
			fields, err := formValues(element)
			if err != nil {
				return nil, err
			}
			list = append(list, fields...)
		}
		return list, nil
	}
}
