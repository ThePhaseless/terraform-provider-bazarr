// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = &notificationResource{}
	_ resource.ResourceWithImportState = &notificationResource{}
)

// notificationResource manages one of the notification services Bazarr lists.
type notificationResource struct{ client *client.Client }

type notificationModel struct {
	Name    string       `tfsdk:"name"`
	URL     types.String `tfsdk:"url"`
	Enabled bool         `tfsdk:"enabled"`
}

// apiNotification is a notification service in Bazarr's JSON. It has no URL
// until someone sets one.
type apiNotification struct {
	Name    string  `json:"name"`
	URL     *string `json:"url"`
	Enabled bool    `json:"enabled"`
}

// NewNotificationResource creates the notification resource.
func NewNotificationResource() resource.Resource { return &notificationResource{} }

func (r *notificationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_notification"
}

func (r *notificationResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = req.ProviderData.(*client.Client)
}

func (r *notificationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages one of the notification services Bazarr offers. Destroying it turns the service off and removes its URL.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the service as Bazarr lists it, such as `Discord`.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"url": schema.StringAttribute{
				MarkdownDescription: "[Apprise URL](https://github.com/caronc/apprise/wiki) of the service, which holds its credentials.",
				Required:            true,
				Sensitive:           true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether Bazarr sends notifications to the service. Default `true`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
		},
	}
}

func (r *notificationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *notificationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *notificationResource) write(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var data notificationModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}
	if err := r.save(ctx, apiNotification{Name: data.Name, URL: data.URL.ValueStringPointer(), Enabled: data.Enabled}); err != nil {
		diags.AddError("Error Updating Bazarr Notification", err.Error())
		return
	}
	diags.Append(state.Set(ctx, data)...)
}

// save writes want and checks that Bazarr has it. Bazarr accepts a name it
// does not know without complaint and ignores it.
func (r *notificationResource) save(ctx context.Context, want apiNotification) error {
	stored, err := r.find(ctx, want.Name)
	if err != nil {
		return err
	}
	if stored == nil {
		return fmt.Errorf("this Bazarr has no notification service %q; use a name from its Notifications page", want.Name)
	}
	body, err := json.Marshal(want)
	if err != nil {
		return err
	}
	if err := r.client.Post(ctx, client.SettingsPath, url.Values{"notifications-providers": {string(body)}}); err != nil {
		return err
	}
	stored, err = r.find(ctx, want.Name)
	if err != nil {
		return err
	}
	if stored == nil || stored.Enabled != want.Enabled || types.StringPointerValue(stored.URL) != types.StringPointerValue(want.URL) {
		return fmt.Errorf("the notification service %q does not hold the new values after the write", want.Name)
	}
	return nil
}

func (r *notificationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var name string
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() {
		return
	}
	stored, err := r.find(ctx, name)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Error Reading Bazarr Notification", err.Error())
	case stored == nil || stored.URL == nil:
		resp.State.RemoveResource(ctx)
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, notificationModel{Name: stored.Name, URL: types.StringPointerValue(stored.URL), Enabled: stored.Enabled})...)
	}
}

func (r *notificationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var name string
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, apiNotification{Name: name}); err != nil {
		resp.Diagnostics.AddError("Error Clearing Bazarr Notification", err.Error())
	}
}

func (r *notificationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

// find returns the service called name, or nil when Bazarr lists none.
func (r *notificationResource) find(ctx context.Context, name string) (*apiNotification, error) {
	section, err := r.client.GetSection(ctx, "notifications")
	if err != nil {
		return nil, err
	}
	var services []apiNotification
	if err := json.Unmarshal(section["providers"], &services); err != nil {
		return nil, fmt.Errorf("reading the Bazarr notification services: %w", err)
	}
	for _, s := range services {
		if s.Name == name {
			return &s, nil
		}
	}
	return nil, nil
}
