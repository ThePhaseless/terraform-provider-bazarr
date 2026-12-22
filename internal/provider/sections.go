// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/numbervalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/numberplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// settingsJSON is written by scripts/settings_table.py, except for the
// descriptions, which are edited there by hand.
//
//go:embed settings.json
var settingsJSON []byte

// section is one section of the Bazarr settings, by the key of each setting.
type section struct {
	Description string             `json:"description"`
	Settings    map[string]setting `json:"settings"`
}

type setting struct {
	Type        string   `json:"type"`
	Values      []any    `json:"values"` // Bazarr rejects any other
	Known       []string `json:"known"`  // Bazarr ignores any other
	Min         *int64   `json:"min"`
	Max         *int64   `json:"max"`
	Sensitive   bool     `json:"sensitive"`
	Description string   `json:"description"`

	key string
}

const unmanaged = " Settings left out keep the value Bazarr has, and destroying the resource leaves all of them in place."

// commandLike matches a leading @word, which Bazarr's settings library runs as a
// command: "@format x" as a password made every settings request fail until a
// restart.
var commandLike = regexp.MustCompile(`^@[a-z_]*( |$)`)

// storedAsIsValidator refuses strings Bazarr turns into something else when it
// saves them. The library validators print the value they refuse, which
// Terraform does not hide even for a sensitive attribute.
type storedAsIsValidator struct{}

func (storedAsIsValidator) Description(context.Context) string {
	return "must be a value Bazarr stores as it is"
}

func (v storedAsIsValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (storedAsIsValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	// A null or unknown value is an empty string here, which passes.
	if rule := brokenRule(req.ConfigValue.ValueString()); rule != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value", fmt.Sprintf("Attribute %s %s.", req.Path, rule))
	}
}

// ValidateSet names the set only: the path of an element holds its value.
func (storedAsIsValidator) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, element := range req.ConfigValue.Elements() {
		s, ok := element.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		rule := brokenRule(s.ValueString())
		if s.ValueString() == "" {
			// Bazarr clears the list when its first element is empty.
			rule = "must not be null or empty"
		}
		if rule != "" {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value", fmt.Sprintf("An element of %s %s.", req.Path, rule))
		}
	}
}

// brokenRule returns why Bazarr would not store value as it is, or nothing.
func brokenRule(value string) string {
	switch {
	case slices.Contains([]string{"true", "false", "None", "null", "undefined"}, value):
		return "must not be true, false, None, null or undefined, which Bazarr stores as something else"
	case commandLike.MatchString(value):
		return "must not start with @ and a lowercase word, such as @format, which Bazarr runs as a command"
	}
	return ""
}

func readSections() (map[string]section, error) {
	var sections map[string]section
	decoder := json.NewDecoder(bytes.NewReader(settingsJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&sections); err != nil {
		return nil, fmt.Errorf("reading settings.json: %w", err)
	}
	return sections, nil
}

// sectionResources returns a constructor for the resource of each section.
func sectionResources() []func() resource.Resource {
	sections, err := readSections()
	if err != nil {
		panic(err) // settings.json is compiled in and the unit tests read it.
	}
	var constructors []func() resource.Resource
	for _, name := range slices.Sorted(maps.Keys(sections)) {
		constructors = append(constructors, func() resource.Resource { return newSectionResource(name, sections[name]) })
	}
	return constructors
}

func newSectionResource(name string, s section) *sectionResource {
	r := &sectionResource{section: name, settings: map[string]setting{}, schema: schema.Schema{
		MarkdownDescription: s.Description + unmanaged,
		Attributes:          map[string]schema.Attribute{},
	}}
	for key, setting := range s.Settings {
		// A key with a dot sits one level deeper in the section.
		attribute := strings.ReplaceAll(key, ".", "_")
		setting.key = key
		r.settings[attribute] = setting
		r.schema.Attributes[attribute] = setting.attribute()
	}
	return r
}

// attribute returns the schema of s. An attribute left out plans as the value
// Bazarr had at the last refresh.
func (s setting) attribute() schema.Attribute {
	switch s.Type {
	case "bool":
		return schema.BoolAttribute{MarkdownDescription: s.Description, Optional: true, Computed: true, Sensitive: s.Sensitive,
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}}
	case "int":
		return schema.Int64Attribute{MarkdownDescription: s.describe(), Optional: true, Computed: true, Sensitive: s.Sensitive,
			PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Validators: s.int64Validators()}
	case "float":
		return schema.NumberAttribute{MarkdownDescription: s.describe(), Optional: true, Computed: true, Sensitive: s.Sensitive,
			PlanModifiers: []planmodifier.Number{numberplanmodifier.UseStateForUnknown()}, Validators: s.numberValidators()}
	case "string":
		return schema.StringAttribute{MarkdownDescription: s.describe(), Optional: true, Computed: true, Sensitive: s.Sensitive,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, Validators: s.stringValidators()}
	case "set":
		return schema.SetAttribute{MarkdownDescription: s.describe(), Optional: true, Computed: true, Sensitive: s.Sensitive, ElementType: types.StringType,
			PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()}, Validators: s.setValidators()}
	case "mappings":
		return schema.ListNestedAttribute{MarkdownDescription: s.Description, Optional: true, Computed: true,
			PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"from": schema.StringAttribute{MarkdownDescription: "Path as Sonarr or Radarr reports it.", Required: true, Validators: []validator.String{withoutComma, storedAsIsValidator{}}},
				"to":   schema.StringAttribute{MarkdownDescription: "The same path as Bazarr sees it.", Required: true, Validators: []validator.String{withoutComma, storedAsIsValidator{}}},
			}}}
	}
	panic("settings.json holds the unknown type " + s.Type)
}

// Bazarr takes a path mapping as "from,to".
var withoutComma = stringvalidator.RegexMatches(regexp.MustCompile(`^[^,]+$`), "must not be empty or contain a comma")

func (s setting) stringValidators() []validator.String {
	if s.Values == nil {
		return []validator.String{storedAsIsValidator{}}
	}
	var values []string
	for _, v := range s.Values {
		values = append(values, fmt.Sprint(v))
	}
	return []validator.String{stringvalidator.OneOf(values...)}
}

func (s setting) setValidators() []validator.Set {
	validators := []validator.Set{storedAsIsValidator{}}
	if s.Known != nil {
		validators = append(validators, knownValidator(s.Known))
	}
	return validators
}

// knownValidator warns about names outside the list. It does not reject them:
// a newer Bazarr may know them.
type knownValidator []string

func (v knownValidator) Description(context.Context) string {
	return "should hold only names Bazarr " + supportedVersion() + " knows"
}

func (v knownValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v knownValidator) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, element := range req.ConfigValue.Elements() {
		name, ok := element.(types.String)
		if ok && !name.IsNull() && !name.IsUnknown() && !slices.Contains(v, name.ValueString()) {
			resp.Diagnostics.AddAttributeWarning(req.Path, "Unknown Name",
				fmt.Sprintf("Bazarr %s does not know %q and ignores it. Check the spelling. A newer Bazarr may know it, and an older one may have dropped it.", supportedVersion(), name.ValueString()))
		}
	}
}

func (s setting) int64Validators() []validator.Int64 {
	var validators []validator.Int64
	if s.Values != nil {
		var values []int64
		for _, v := range s.Values {
			n, _ := strconv.ParseInt(fmt.Sprint(v), 10, 64)
			values = append(values, n)
		}
		validators = append(validators, int64validator.OneOf(values...))
	}
	if s.Min != nil {
		validators = append(validators, int64validator.AtLeast(*s.Min))
	}
	if s.Max != nil {
		validators = append(validators, int64validator.AtMost(*s.Max))
	}
	return validators
}

func (s setting) numberValidators() []validator.Number {
	if s.Values == nil {
		return nil
	}
	var values []*big.Float
	for _, v := range s.Values {
		n, _ := parseNumber(fmt.Sprint(v))
		values = append(values, n)
	}
	return []validator.Number{numbervalidator.OneOf(values...)}
}

// parseNumber reads s with the precision Terraform uses, so 0.1 equals 0.1.
func parseNumber(s string) (*big.Float, error) {
	n, _, err := big.ParseFloat(s, 10, 512, big.ToNearestEven)
	return n, err
}

// describe returns the description of s with the values it takes.
func (s setting) describe() string {
	switch {
	case s.Known != nil:
		return s.Description + " Bazarr " + supportedVersion() + " knows `" + strings.Join(s.Known, "`, `") + "`."
	case s.Values != nil:
		var values []string
		for _, v := range s.Values {
			if v == "" {
				values = append(values, "`\"\"` (none)")
			} else {
				values = append(values, fmt.Sprintf("`%v`", v))
			}
		}
		return s.Description + " One of " + strings.Join(values, ", ") + "."
	case s.Min != nil && s.Max != nil:
		return fmt.Sprintf("%s From %d to %d.", s.Description, *s.Min, *s.Max)
	case s.Min != nil:
		return fmt.Sprintf("%s At least %d.", s.Description, *s.Min)
	case s.Max != nil:
		return fmt.Sprintf("%s At most %d.", s.Description, *s.Max)
	}
	return s.Description
}

//go:embed supported_bazarr_version.env
var supportedVersionEnv string

// supportedVersion returns the Bazarr version this release is tested with.
func supportedVersion() string {
	return strings.TrimPrefix(strings.TrimSpace(supportedVersionEnv), "BAZARR_VERSION=")
}
