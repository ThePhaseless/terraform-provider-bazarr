// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &languagesResource{}
	_ resource.ResourceWithImportState = &languagesResource{}
)

// languagesResource manages which languages Bazarr offers.
type languagesResource struct{ client *client.Client }

type languagesModel struct {
	Enabled []string `tfsdk:"enabled"`
}

// NewLanguagesResource creates the languages resource.
func NewLanguagesResource() resource.Resource { return &languagesResource{} }

func (r *languagesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_languages"
}

func (r *languagesResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = req.ProviderData.(*client.Client)
}

func (r *languagesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the languages Bazarr offers for language profiles. Declare it once. Destroying it leaves the languages as they are.",
		Attributes: map[string]schema.Attribute{
			"enabled": schema.SetAttribute{
				MarkdownDescription: "Codes of the enabled languages, such as `en`. Every other language is disabled.",
				Required:            true,
				ElementType:         types.StringType,
				Validators:          []validator.Set{setvalidator.NoNullValues()},
			},
		},
	}
}

func (r *languagesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *languagesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *languagesResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	r.read(ctx, &resp.State, &resp.Diagnostics)
}

// Delete leaves the languages as they are: Bazarr always has the list.
func (r *languagesResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

// ImportState ignores the import ID, since Bazarr has one list.
func (r *languagesResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	r.read(ctx, &resp.State, &resp.Diagnostics)
}

func (r *languagesResource) read(ctx context.Context, state *tfsdk.State, diags *diag.Diagnostics) {
	_, enabled, err := storedLanguages(ctx, r.client)
	if err != nil {
		diags.AddError("Error Reading Bazarr Languages", err.Error())
		return
	}
	diags.Append(state.Set(ctx, languagesModel{Enabled: enabled})...)
}

func (r *languagesResource) write(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var data languagesModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}
	// Bazarr disables every language first and skips a code it does not know.
	if err := checkLanguages(ctx, r.client, data.Enabled); err != nil {
		diags.AddError("Error Checking Bazarr Languages", err.Error())
		return
	}
	codes := data.Enabled
	if len(codes) == 0 {
		codes = []string{""} // one empty field disables every language
	}
	if err := r.client.Post(ctx, client.SettingsPath, url.Values{"languages-enabled": codes}); err != nil {
		diags.AddError("Error Updating Bazarr Languages", err.Error())
		return
	}
	r.read(ctx, state, diags)
}

// checkLanguages returns an error that names the codes Bazarr has no language for.
func checkLanguages(ctx context.Context, c *client.Client, codes []string) error {
	all, _, err := storedLanguages(ctx, c)
	if err != nil {
		return err
	}
	unknown := slices.DeleteFunc(slices.Clone(codes), func(code string) bool { return slices.Contains(all, code) })
	if len(unknown) > 0 {
		return fmt.Errorf("Bazarr has no language with the code %s", strings.Join(unknown, ", ")) //nolint:staticcheck // Bazarr is a name.
	}
	return nil
}

// storedLanguages returns the codes of all languages and of the enabled ones.
func storedLanguages(ctx context.Context, c *client.Client) (all, enabled []string, err error) {
	var languages []struct {
		Code    string `json:"code2"`
		Enabled bool   `json:"enabled"`
	}
	if err := c.Get(ctx, client.LanguagesPath, &languages); err != nil {
		return nil, nil, err
	}
	enabled = []string{} // an empty set, not a null one
	for _, l := range languages {
		all = append(all, l.Code)
		if l.Enabled {
			enabled = append(enabled, l.Code)
		}
	}
	return all, enabled, nil
}
