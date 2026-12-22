// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"bazarr": providerserver.NewProtocol6WithError(New("test")()),
}

func testAccPreCheck(t *testing.T) {
	t.Helper()

	for _, env := range []string{"BAZARR_ENDPOINT", "BAZARR_API_KEY"} {
		if os.Getenv(env) == "" {
			t.Fatalf("%s must be set for acceptance tests", env)
		}
	}
}

// TestUnitProviderSchemaValidates serves the schema as Terraform asks for it,
// so a schema shape the framework rejects fails without an acceptance run.
func TestUnitProviderSchemaValidates(t *testing.T) {
	srv, err := testAccProtoV6ProviderFactories["bazarr"]()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("%s: %s", d.Summary, d.Detail)
	}
	sections, err := readSections()
	if err != nil {
		t.Fatal(err)
	}
	served := 0
	for name := range resp.ResourceSchemas {
		if strings.HasSuffix(name, "_configuration") {
			served++
		}
	}
	if served != len(sections) {
		t.Errorf("the provider serves %d section resources, want %d", served, len(sections))
	}
	for _, name := range []string{"bazarr_general_configuration", "bazarr_subsync_configuration", "bazarr_opensubtitlescom_configuration",
		"bazarr_languages", "bazarr_language_profile", "bazarr_series_language_profile", "bazarr_movie_language_profile", "bazarr_notification"} {
		if _, ok := resp.ResourceSchemas[name]; !ok {
			t.Errorf("the provider serves no %s schema", name)
		}
	}
}

// configure configures the provider with endpoint and an API key from the
// environment.
func configure(t *testing.T, endpoint any) provider.ConfigureResponse {
	t.Helper()

	t.Setenv("BAZARR_API_KEY", "key")
	p := New("test")()
	var s provider.SchemaResponse
	p.Schema(t.Context(), provider.SchemaRequest{}, &s)
	config := tfsdk.Config{Schema: s.Schema, Raw: tftypes.NewValue(s.Schema.Type().TerraformType(t.Context()), map[string]tftypes.Value{
		"endpoint": tftypes.NewValue(tftypes.String, endpoint),
		"api_key":  tftypes.NewValue(tftypes.String, nil),
	})}
	var resp provider.ConfigureResponse
	p.Configure(t.Context(), provider.ConfigureRequest{Config: config}, &resp)
	return resp
}

func TestUnitConfigure(t *testing.T) {
	for _, tt := range []struct {
		name     string
		endpoint any
		env      string
		want     string
	}{
		{"environment", nil, "http://bazarr.invalid", ""},
		{"missing", nil, "", "BAZARR_ENDPOINT"},
		// An unknown endpoint must not fall back to BAZARR_ENDPOINT.
		{"unknown", tftypes.UnknownValue, "http://another-server.invalid", "endpoint is unknown until apply"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BAZARR_ENDPOINT", tt.env)
			resp := configure(t, tt.endpoint)
			if tt.want == "" {
				if resp.Diagnostics.HasError() || resp.ResourceData == nil {
					t.Errorf("Configure() = %v with resource data %v, want a client", resp.Diagnostics, resp.ResourceData)
				}
				return
			}
			if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), tt.want) || resp.ResourceData != nil {
				t.Errorf("Configure() = %v with resource data %v, want %q", resp.Diagnostics, resp.ResourceData, tt.want)
			}
		})
	}
}

func TestUnitConfigureWarnsAboutAnotherVersion(t *testing.T) {
	server := func(version string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"data": {"bazarr_version": %q}}`, version)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	closed := httptest.NewServer(nil)
	closed.Close()
	for name, tt := range map[string]struct {
		endpoint string
		warnings int
	}{
		"another version":    {server("1.0.0"), 1},
		"supported version":  {server(supportedVersion()), 0},
		"unreachable server": {closed.URL, 0},
	} {
		resp := configure(t, tt.endpoint)
		if resp.Diagnostics.HasError() || resp.ResourceData == nil || resp.Diagnostics.WarningsCount() != tt.warnings {
			t.Errorf("%s: Configure() = %v, want a client and %d warnings", name, resp.Diagnostics, tt.warnings)
		}
	}
}
