// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

// Package provider implements the Bazarr Terraform provider.
package provider

import (
	"context"
	"fmt"
	"os"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

var _ provider.Provider = &BazarrProvider{}

// BazarrProvider defines the provider implementation.
type BazarrProvider struct {
	version string
}

// BazarrProviderModel describes the provider data model.
type BazarrProviderModel struct {
	Endpoint types.String `tfsdk:"endpoint"`
	APIKey   types.String `tfsdk:"api_key"`
}

// New creates a new provider factory function.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &BazarrProvider{version: version}
	}
}

// Metadata names the provider.
func (p *BazarrProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "bazarr"
	resp.Version = p.version
}

// Schema describes the provider configuration.
func (p *BazarrProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the settings of a [Bazarr](https://www.bazarr.media/) server: every section of its settings, such as subtitle providers, Sonarr and Radarr, and its languages, language profiles and notifications.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "The URL of the Bazarr server, with its base URL if it has one (e.g., `http://localhost:6767`). Can also be set via the `BAZARR_ENDPOINT` environment variable.",
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"api_key": schema.StringAttribute{
				MarkdownDescription: "The API key of the Bazarr server, from Settings, General. Can also be set via the `BAZARR_API_KEY` environment variable.",
				Optional:            true,
				Sensitive:           true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
		},
	}
}

// Configure creates the API client the resources share.
func (p *BazarrProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var data BazarrProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	setting := func(name string, value types.String, env string) string {
		// A value unknown until apply must not fall back to the environment,
		// which may name another server.
		if value.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown Bazarr provider configuration",
				fmt.Sprintf("The provider's %s is unknown until apply, so the provider cannot connect to Bazarr to plan. Apply the resources it depends on first, for example with -target, or set it to a value known at plan time.", name))
			return ""
		}
		v := value.ValueString()
		if value.IsNull() {
			v = os.Getenv(env)
		}
		if v == "" {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Missing Bazarr provider configuration",
				fmt.Sprintf("Set %s in the provider configuration or via the %s environment variable.", name, env))
		}
		return v
	}
	endpoint := setting("endpoint", data.Endpoint, "BAZARR_ENDPOINT")
	apiKey := setting("api_key", data.APIKey, "BAZARR_API_KEY")
	if resp.Diagnostics.HasError() {
		return
	}
	c := client.NewClient(endpoint, apiKey)
	if version := c.Version(ctx); version != "" && version != supportedVersion() {
		resp.Diagnostics.AddWarning("Bazarr version differs from the supported one", fmt.Sprintf(
			"The server runs Bazarr %s, and this provider release supports %s. Settings the two do not share fail or are ignored. Use the provider release for your Bazarr version.", version, supportedVersion()))
	}
	resp.ResourceData = c
}

// Resources lists the resources: one for each section of the settings, and those
// for what the web interface keeps outside its settings.
func (p *BazarrProvider) Resources(context.Context) []func() resource.Resource {
	return append(sectionResources(),
		NewLanguagesResource,
		NewLanguageProfileResource,
		NewSeriesLanguageProfileResource,
		NewMovieLanguageProfileResource,
		NewNotificationResource,
	)
}

// DataSources lists no data sources.
func (p *BazarrProvider) DataSources(context.Context) []func() datasource.DataSource {
	return nil
}
