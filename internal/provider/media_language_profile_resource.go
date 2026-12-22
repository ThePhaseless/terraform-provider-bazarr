// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &mediaLanguageProfileResource{}
	_ resource.ResourceWithImportState = &mediaLanguageProfileResource{}
)

// mediaLanguageProfileResource assigns a language profile to a series or movie.
type mediaLanguageProfileResource struct {
	kind   string // series or movie, which also names the ID attribute
	path   string
	param  string // the form field and query parameter of the ID
	source string
	client *client.Client
}

// NewSeriesLanguageProfileResource creates the resource for series.
func NewSeriesLanguageProfileResource() resource.Resource {
	return &mediaLanguageProfileResource{kind: "series", path: "/api/series", param: "seriesid", source: "Sonarr"}
}

// NewMovieLanguageProfileResource creates the resource for movies.
func NewMovieLanguageProfileResource() resource.Resource {
	return &mediaLanguageProfileResource{kind: "movie", path: "/api/movies", param: "radarrid", source: "Radarr"}
}

func (r *mediaLanguageProfileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.kind + "_language_profile"
}

func (r *mediaLanguageProfileResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = req.ProviderData.(*client.Client)
}

func (r *mediaLanguageProfileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Assigns a language profile to one " + r.kind + ", which Bazarr must already know from " + r.source + ". Destroying it leaves the " + r.kind + " without a profile.",
		Attributes: map[string]schema.Attribute{
			r.kind + "_id": schema.Int64Attribute{
				MarkdownDescription: "ID the " + r.kind + " has in " + r.source + ". A change replaces the resource.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"profile_id": schema.Int64Attribute{
				MarkdownDescription: "ID of the `bazarr_language_profile`. Left out, the " + r.kind + " has no profile, and Bazarr searches no subtitles for it.",
				Optional:            true,
			},
		},
	}
}

// find returns the profile of the media called id, and whether Bazarr has it.
func (r *mediaLanguageProfileResource) find(ctx context.Context, id int64) (types.Int64, bool, error) {
	var found struct {
		Data []struct {
			ProfileID *int64 `json:"profileId"`
		} `json:"data"`
	}
	err := r.client.Get(ctx, r.path+"?"+url.Values{r.param + "[]": {strconv.FormatInt(id, 10)}}.Encode(), &found)
	if err != nil || len(found.Data) == 0 {
		return types.Int64Null(), false, err
	}
	return types.Int64PointerValue(found.Data[0].ProfileID), true, nil
}

// assign gives the media called id the profile, or none when it is null, and
// checks that Bazarr has it.
func (r *mediaLanguageProfileResource) assign(ctx context.Context, id int64, profile types.Int64) error {
	_, ok, err := r.find(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		// Bazarr answers 204 for media it does not have.
		return fmt.Errorf("no %s %d in Bazarr, which learns about it at the next sync with %s", r.kind, id, r.source)
	}
	value := "null"
	if !profile.IsNull() {
		// Bazarr answers a profile it does not have with a bare 500.
		var profiles []client.Profile
		if err := r.client.Get(ctx, client.ProfilesPath, &profiles); err != nil {
			return err
		}
		if !slices.ContainsFunc(profiles, func(p client.Profile) bool { return profileID(p) == profile.ValueInt64() }) {
			return fmt.Errorf("Bazarr has no language profile %d", profile.ValueInt64()) //nolint:staticcheck // Bazarr is a name.
		}
		value = strconv.FormatInt(profile.ValueInt64(), 10)
	}
	if err := r.client.Post(ctx, r.path, url.Values{r.param: {strconv.FormatInt(id, 10)}, "profileid": {value}}); err != nil {
		return err
	}
	stored, _, err := r.find(ctx, id)
	if err == nil && !stored.Equal(profile) {
		err = fmt.Errorf("the %s %d does not have the new language profile after the write", r.kind, id)
	}
	return err
}

func (r *mediaLanguageProfileResource) write(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var id, profile types.Int64
	diags.Append(plan.GetAttribute(ctx, path.Root(r.kind+"_id"), &id)...)
	diags.Append(plan.GetAttribute(ctx, path.Root("profile_id"), &profile)...)
	if diags.HasError() {
		return
	}
	if err := r.assign(ctx, id.ValueInt64(), profile); err != nil {
		diags.AddError("Error Assigning Bazarr Language Profile", err.Error())
		return
	}
	state.Raw = plan.Raw
}

func (r *mediaLanguageProfileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *mediaLanguageProfileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *mediaLanguageProfileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(r.kind+"_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	profile, ok, err := r.find(ctx, id.ValueInt64())
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Error Reading Bazarr Language Profile", err.Error())
	case !ok:
		resp.State.RemoveResource(ctx)
	default:
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile_id"), profile)...)
	}
}

func (r *mediaLanguageProfileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(r.kind+"_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Media gone from Bazarr has no profile to clear.
	_, ok, err := r.find(ctx, id.ValueInt64())
	if err == nil && ok {
		err = r.assign(ctx, id.ValueInt64(), types.Int64Null())
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Clearing Bazarr Language Profile", err.Error())
	}
}

func (r *mediaLanguageProfileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Import ID", "Use the ID the "+r.kind+" has in "+r.source+", a number.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.kind+"_id"), id)...)
}
