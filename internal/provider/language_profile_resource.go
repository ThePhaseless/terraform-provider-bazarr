// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

// anyCutoff is the cutoff Bazarr reads as any language or group.
const anyCutoff = 65535

var (
	_ resource.ResourceWithConfigure      = &languageProfileResource{}
	_ resource.ResourceWithImportState    = &languageProfileResource{}
	_ resource.ResourceWithValidateConfig = &languageProfileResource{}
)

// languageProfileResource manages one language profile.
type languageProfileResource struct{ client *client.Client }

type languageProfileModel struct {
	ID             types.Int64            `tfsdk:"id"`
	Name           string                 `tfsdk:"name"`
	Languages      []profileLanguageModel `tfsdk:"languages"`
	Groups         []profileGroupModel    `tfsdk:"groups"`
	Cutoff         *int64                 `tfsdk:"cutoff"`
	MustContain    []string               `tfsdk:"must_contain"`
	MustNotContain []string               `tfsdk:"must_not_contain"`
	OriginalFormat bool                   `tfsdk:"original_format"`
	Tag            *string                `tfsdk:"tag"`
}

type profileGroupModel struct {
	Operator  string                 `tfsdk:"operator"`
	Languages []profileLanguageModel `tfsdk:"languages"`
}

type profileLanguageModel struct {
	Language string `tfsdk:"language"`
	Type     string `tfsdk:"type"`
	Include  string `tfsdk:"include"`
}

// apiProfile is a language profile in Bazarr's JSON.
type apiProfile struct {
	ID             int64         `json:"profileId"`
	Name           string        `json:"name"`
	Type           string        `json:"profileType"`
	Cutoff         *int64        `json:"cutoff"`
	Items          []apiLanguage `json:"items"`
	Groups         []apiGroup    `json:"groups,omitempty"`
	MustContain    []string      `json:"mustContain"`
	MustNotContain []string      `json:"mustNotContain"`
	OriginalFormat *int64        `json:"originalFormat"`
	Tag            *string       `json:"tag"`
}

type apiGroup struct {
	ID       int64         `json:"id"`
	Operator string        `json:"operator"`
	Items    []apiLanguage `json:"items"`
}

// apiLanguage holds its flags as "True" and "False"; HI can also be "Excluded".
type apiLanguage struct {
	ID               int64  `json:"id"`
	Language         string `json:"language"`
	HI               string `json:"hi"`
	Forced           string `json:"forced"`
	AudioExclude     string `json:"audio_exclude"`
	AudioOnlyInclude string `json:"audio_only_include"`
}

// NewLanguageProfileResource creates the language profile resource.
func NewLanguageProfileResource() resource.Resource { return &languageProfileResource{} }

func (r *languageProfileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_language_profile"
}

func (r *languageProfileResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = req.ProviderData.(*client.Client)
}

func (r *languageProfileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	languages := func(desc string) schema.ListNestedAttribute {
		return schema.ListNestedAttribute{
			MarkdownDescription: desc,
			Optional:            true,
			Validators:          []validator.List{listvalidator.SizeAtLeast(1)},
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"language": schema.StringAttribute{
					MarkdownDescription: "Code of a language Bazarr lists, such as `en` or `pb`. Another code fails the apply before anything is written. Enable the language in `bazarr_languages` too: Bazarr recognizes subtitle files beside the media only in enabled languages.",
					Required:            true,
					Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				},
				"type": schema.StringAttribute{
					MarkdownDescription: "Kind of subtitle: `normal` takes hearing-impaired ones too, `hi` only hearing-impaired ones, `non_hi` none of those, and `forced` only the ones for foreign parts. Default `normal`.",
					Optional:            true,
					Computed:            true,
					Default:             stringdefault.StaticString("normal"),
					Validators:          []validator.String{stringvalidator.OneOf("normal", "hi", "non_hi", "forced")},
				},
				"include": schema.StringAttribute{
					MarkdownDescription: "When to want the subtitle: `always`, `audio_only_include` when the audio is in this language, or `audio_exclude` when it is not. Default `always`.",
					Optional:            true,
					Computed:            true,
					Default:             stringdefault.StaticString("always"),
					Validators:          []validator.String{stringvalidator.OneOf("always", "audio_only_include", "audio_exclude")},
				},
			}},
		}
	}
	basic := languages("Languages of a basic profile, which wants all of them. Set either this or `groups`.")
	basic.Validators = append(basic.Validators, listvalidator.ExactlyOneOf(path.MatchRoot("groups")))
	inGroup := languages("Languages of the group.")
	inGroup.Optional, inGroup.Required = false, true
	phrases := func(desc string) schema.SetAttribute {
		return schema.SetAttribute{
			MarkdownDescription: desc,
			ElementType:         types.StringType,
			Optional:            true,
			Computed:            true,
			Default:             setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
			Validators:          []validator.Set{setvalidator.NoNullValues()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages one language profile: the subtitles Bazarr wants for a series or movie. Other profiles stay as they are. Destroying it also takes it away from every series and movie that uses it, and from the default profiles in `bazarr_general_configuration`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				MarkdownDescription: "ID of the profile, which Bazarr's other settings refer to.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the profile.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"languages": basic,
			"groups": schema.ListNestedAttribute{
				MarkdownDescription: "Groups of languages, which make an enhanced profile. Bazarr wants every group satisfied.",
				Optional:            true,
				Validators:          []validator.List{listvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"operator": schema.StringAttribute{
						MarkdownDescription: "`AND` when the group needs all of its languages, `OR` when one is enough. Default `AND`.",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("AND"),
						Validators:          []validator.String{stringvalidator.OneOf("AND", "OR")},
					},
					"languages": inGroup,
				}},
			},
			"cutoff": schema.Int64Attribute{
				MarkdownDescription: "Position, counted from 1, of the language or group that ends the search once it is satisfied, or `65535` for any of them. Left out, Bazarr searches until it has everything.",
				Optional:            true,
				Validators:          []validator.Int64{int64validator.Between(1, anyCutoff)},
			},
			"must_contain":     phrases("Words or regular expressions the release info of a subtitle must contain, all of them. Default empty."),
			"must_not_contain": phrases("Words or regular expressions that rule out a subtitle when its release info contains one. Default empty."),
			"original_format": schema.BoolAttribute{
				MarkdownDescription: "Whether to keep subtitles in the format they were made in instead of converting them to SRT. Default `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"tag": schema.StringAttribute{
				MarkdownDescription: "Sonarr or Radarr tag that gives a series or movie this profile, when `serie_tag_enabled` or `movie_tag_enabled` in `bazarr_general_configuration` is on.",
				Optional:            true,
				Validators:          []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9_-]+$`), "must hold only lowercase letters, digits, _ and -")},
			},
		},
	}
}

// ValidateConfig checks that the cutoff names an existing language or group.
func (r *languageProfileResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	// Values of other resources are unknown here, which plain Go types cannot hold.
	var cutoff types.Int64
	var items, groups types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("cutoff"), &cutoff)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("languages"), &items)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("groups"), &groups)...)
	if items.IsNull() {
		items = groups
	}
	if resp.Diagnostics.HasError() || cutoff.IsNull() || cutoff.IsUnknown() || cutoff.ValueInt64() == anyCutoff || items.IsNull() || items.IsUnknown() {
		return
	}
	if n := len(items.Elements()); cutoff.ValueInt64() > int64(n) {
		resp.Diagnostics.AddAttributeError(path.Root("cutoff"), "Invalid Attribute Value",
			fmt.Sprintf("The profile has %d languages or groups, so cutoff must be at most %d, or %d for any of them.", n, n, anyCutoff))
	}
}

func (r *languageProfileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *languageProfileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *languageProfileResource) write(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var data languageProfileModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}
	// Bazarr stores a code it does not know. With one in the profile of a series,
	// it answers every request for the series list with 500.
	if err := checkLanguages(ctx, r.client, data.codes()); err != nil {
		diags.AddError("Error Checking Bazarr Languages", err.Error())
		return
	}
	created := data.ID.IsUnknown()
	err := r.client.ChangeProfiles(ctx, func(profiles []client.Profile) ([]client.Profile, error) {
		at := slices.IndexFunc(profiles, func(p client.Profile) bool { return profileID(p) == data.ID.ValueInt64() })
		if created {
			highest := int64(0)
			for _, p := range profiles {
				highest = max(highest, profileID(p))
			}
			data.ID = types.Int64Value(highest + 1)
		}
		raw, err := json.Marshal(data.toAPI())
		if err != nil {
			return nil, err
		}
		var profile client.Profile
		if err := json.Unmarshal(raw, &profile); err != nil {
			return nil, err
		}
		if at < 0 {
			return append(profiles, profile), nil
		}
		// A field the provider does not know keeps its value.
		delete(profiles[at], "groups")
		maps.Copy(profiles[at], profile)
		return profiles, nil
	})
	if err != nil {
		diags.AddError("Error Writing Bazarr Language Profile", err.Error())
		return
	}
	if created {
		// Without its ID in state, a profile that cannot be read back now would be
		// left behind, and the next apply would add another.
		diags.Append(state.Set(ctx, data)...)
	}
	stored, err := r.find(ctx, data.ID.ValueInt64())
	if err == nil && !reflect.DeepEqual(stored, &data) {
		err = fmt.Errorf("language profile %q does not hold the new values after the write", data.Name)
	}
	if err != nil {
		diags.AddError("Error Reading Bazarr Language Profile", err.Error())
		return
	}
	diags.Append(state.Set(ctx, data)...)
}

func (r *languageProfileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	stored, err := r.find(ctx, id.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Bazarr Language Profile", err.Error())
		return
	}
	if stored == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, stored)...)
}

func (r *languageProfileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.clearDefaults(ctx, id.ValueInt64()); err != nil {
		resp.Diagnostics.AddError("Error Clearing Bazarr Default Language Profile", err.Error())
		return
	}
	err := r.client.ChangeProfiles(ctx, func(profiles []client.Profile) ([]client.Profile, error) {
		return slices.DeleteFunc(profiles, func(p client.Profile) bool { return profileID(p) == id.ValueInt64() }), nil
	})
	if err == nil {
		var stored *languageProfileModel
		if stored, err = r.find(ctx, id.ValueInt64()); err == nil && stored != nil {
			err = fmt.Errorf("language profile %q is still there after the delete", stored.Name)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Deleting Bazarr Language Profile", err.Error())
	}
}

// clearDefaults empties the default profiles that name the profile called id:
// Bazarr cannot add a series whose default profile is gone.
func (r *languageProfileResource) clearDefaults(ctx context.Context, id int64) error {
	defaults := func() (url.Values, error) {
		general, err := r.client.GetSection(ctx, "general")
		form := url.Values{}
		for _, key := range []string{"serie_default_profile", "movie_default_profile"} {
			// Bazarr turns a string of digits into a number, except in a pinned setting.
			raw, _ := lookup(general, key)
			if strings.Trim(string(raw), `"`) == strconv.FormatInt(id, 10) {
				form.Set("settings-general-"+key, "")
			}
		}
		return form, err
	}
	form, err := defaults()
	if err != nil || len(form) == 0 {
		return err
	}
	if err := r.client.Post(ctx, client.SettingsPath, form); err != nil {
		return err
	}
	if form, err = defaults(); err == nil && len(form) > 0 {
		err = fmt.Errorf("a default profile still names language profile %d after the write; remove the environment variable that starts with DYNACONF_ if one sets it", id)
	}
	return err
}

func (r *languageProfileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Import ID", "Use the ID of the language profile, a number.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func (r *languageProfileResource) find(ctx context.Context, id int64) (*languageProfileModel, error) {
	var profiles []apiProfile
	if err := r.client.Get(ctx, client.ProfilesPath, &profiles); err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if p.ID == id {
			return p.toModel(), nil
		}
	}
	return nil, nil
}

func profileID(p client.Profile) int64 {
	id, _ := strconv.ParseInt(string(p["profileId"]), 10, 64)
	return id
}

// codes returns the language codes of the profile and its groups.
func (m languageProfileModel) codes() []string {
	var codes []string
	for _, group := range append(m.Groups, profileGroupModel{Languages: m.Languages}) {
		for _, l := range group.Languages {
			codes = append(codes, l.Language)
		}
	}
	return codes
}

// toAPI numbers the languages and groups by position, so a cutoff that is a
// position is also the ID Bazarr wants.
func (m languageProfileModel) toAPI() apiProfile {
	format := int64(0)
	if m.OriginalFormat {
		format = 1
	}
	p := apiProfile{ID: m.ID.ValueInt64(), Name: m.Name, Type: "basic", Cutoff: m.Cutoff, MustContain: m.MustContain, MustNotContain: m.MustNotContain, OriginalFormat: &format, Tag: m.Tag}
	next := int64(0)
	convert := func(languages []profileLanguageModel) []apiLanguage {
		items := []apiLanguage{}
		for _, l := range languages {
			next++
			item := apiLanguage{ID: next, Language: l.Language, HI: "False", Forced: python(l.Type == "forced"), AudioExclude: python(l.Include == "audio_exclude"), AudioOnlyInclude: python(l.Include == "audio_only_include")}
			switch l.Type {
			case "hi":
				item.HI = "True"
			case "non_hi":
				item.HI = "Excluded"
			}
			items = append(items, item)
		}
		return items
	}
	p.Items = convert(m.Languages)
	for i, g := range m.Groups {
		p.Type = "enhanced"
		p.Groups = append(p.Groups, apiGroup{ID: int64(i) + 1, Operator: g.Operator, Items: convert(g.Languages)})
	}
	return p
}

func python(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func (p apiProfile) toModel() *languageProfileModel {
	convert := func(items []apiLanguage) []profileLanguageModel {
		var languages []profileLanguageModel
		for _, item := range items {
			l := profileLanguageModel{Language: item.Language, Type: "normal", Include: "always"}
			switch {
			case item.Forced == "True":
				l.Type = "forced"
			case item.HI == "True":
				l.Type = "hi"
			case item.HI == "Excluded":
				l.Type = "non_hi"
			}
			switch {
			case item.AudioExclude == "True":
				l.Include = "audio_exclude"
			case item.AudioOnlyInclude == "True":
				l.Include = "audio_only_include"
			}
			languages = append(languages, l)
		}
		return languages
	}
	m := &languageProfileModel{ID: types.Int64Value(p.ID), Name: p.Name, Cutoff: p.Cutoff, MustContain: p.MustContain, MustNotContain: p.MustNotContain, OriginalFormat: p.OriginalFormat != nil && *p.OriginalFormat != 0}
	if p.Tag != nil && *p.Tag != "" {
		m.Tag = p.Tag
	}
	var ids []int64
	if p.Type == "enhanced" {
		for _, g := range p.Groups {
			ids = append(ids, g.ID)
			m.Groups = append(m.Groups, profileGroupModel{Operator: g.Operator, Languages: convert(g.Items)})
		}
	} else {
		m.Languages = convert(p.Items)
		for _, item := range p.Items {
			ids = append(ids, item.ID)
		}
	}
	// The UI numbers languages and groups in any order. Bazarr reads a cutoff that
	// names none of them as no cutoff.
	if p.Cutoff != nil && *p.Cutoff != anyCutoff {
		m.Cutoff = nil
		if at := slices.Index(ids, *p.Cutoff); at >= 0 {
			position := int64(at) + 1
			m.Cutoff = &position
		}
	}
	return m
}
