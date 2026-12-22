// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"net/url"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

func TestAccGeneralConfiguration(t *testing.T) {
	const address = "bazarr_general_configuration.test"
	const config = `
resource "bazarr_general_configuration" "test" {
  enabled_providers   = ["subvault", "animetosho", "animesubinfo", "embeddedsubtitles", "napiprojekt", "napisy24", "opensubtitlescom", "yifysubtitles"]
  minimum_score       = 85
  minimum_score_movie = 93
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "enabled_providers.#", "8"),
					resource.TestCheckTypeSetElemAttr(address, "enabled_providers.*", "napisy24"),
					resource.TestCheckResourceAttr(address, "minimum_score", "85"),
					resource.TestCheckResourceAttr(address, "minimum_score_movie", "93"),
				),
			},
			{
				ResourceName:                         address,
				ImportState:                          true,
				ImportStateId:                        "general",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "minimum_score",
			},
			{
				// The order of providers means nothing to Bazarr, so it is no drift.
				PreConfig: func() {
					c := client.NewClient(os.Getenv("BAZARR_ENDPOINT"), os.Getenv("BAZARR_API_KEY"))
					if err := c.Post(t.Context(), client.SettingsPath, url.Values{"settings-general-enabled_providers": {"yifysubtitles", "opensubtitlescom", "napisy24", "napiprojekt", "embeddedsubtitles", "animesubinfo", "animetosho", "subvault"}}); err != nil {
						t.Fatal(err)
					}
				},
				Config:   config,
				PlanOnly: true,
			},
			{
				// A score changed in Bazarr is put back.
				PreConfig: func() {
					c := client.NewClient(os.Getenv("BAZARR_ENDPOINT"), os.Getenv("BAZARR_API_KEY"))
					if err := c.Post(t.Context(), client.SettingsPath, url.Values{"settings-general-minimum_score": {"10"}}); err != nil {
						t.Fatal(err)
					}
				},
				Config: config,
				Check:  resource.TestCheckResourceAttr(address, "minimum_score", "85"),
			},
			{
				// Settings left out keep their value.
				Config: `
resource "bazarr_general_configuration" "test" {
  enabled_providers = []
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "enabled_providers.#", "0"),
					resource.TestCheckResourceAttr(address, "minimum_score", "85"),
					resource.TestCheckResourceAttr(address, "minimum_score_movie", "93"),
				),
			},
		},
	})
}

func TestAccOpenSubtitlesComConfiguration(t *testing.T) {
	const address = "bazarr_opensubtitlescom_configuration.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "bazarr_opensubtitlescom_configuration" "test" {
  username = "true"
}
`,
				ExpectError: regexp.MustCompile(`Invalid Attribute Value`),
			},
			{
				Config: `
resource "bazarr_opensubtitlescom_configuration" "test" {
  password = "@format x"
}
`,
				ExpectError: regexp.MustCompile(`which Bazarr runs as a`),
			},
			{
				Config: `
resource "bazarr_opensubtitlescom_configuration" "test" {
  username = "007"
}
`,
				ExpectError: regexp.MustCompile(`Bazarr Changed the Value`),
			},
			{
				Config: `
resource "bazarr_opensubtitlescom_configuration" "test" {
  username = "12345"
  password = "0099"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "username", "12345"),
					resource.TestCheckResourceAttr(address, "password", "0099"),
				),
			},
			{
				ResourceName:                         address,
				ImportState:                          true,
				ImportStateId:                        "opensubtitlescom",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "username",
			},
			{
				Config: `
resource "bazarr_opensubtitlescom_configuration" "test" {
  username = "user"
  password = "@Home &+=%\" ż"
}
`,
				Check: resource.TestCheckResourceAttr(address, "username", "user"),
			},
		},
	})
}
