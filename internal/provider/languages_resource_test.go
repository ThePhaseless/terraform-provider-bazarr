// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccLanguages(t *testing.T) {
	const address = "bazarr_languages.test"
	config := func(enabled string) string {
		return fmt.Sprintf(`
resource "bazarr_languages" "test" {
  enabled = %s
}
`, enabled)
	}
	// stored checks the languages Bazarr has enabled, not only the state.
	stored := func(want ...string) error {
		_, enabled, err := storedLanguages(t.Context(), testAccClient())
		slices.Sort(enabled)
		if err == nil && !slices.Equal(enabled, want) {
			err = fmt.Errorf("the enabled languages are %v, want %v", enabled, want)
		}
		return err
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`["pl", "en"]`),
				Check:  func(*terraform.State) error { return stored("en", "pl") },
			},
			{Config: config(`["en", "zz"]`), ExpectError: regexp.MustCompile("the code zz")},
			{
				PreConfig: func() {
					if err := stored("en", "pl"); err != nil {
						t.Error(err)
					}
				},
				Config:   config(`["en", "pl"]`),
				PlanOnly: true,
			},
			{
				ResourceName:                         address,
				ImportState:                          true,
				ImportStateId:                        "languages",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "enabled.#",
			},
			{
				Config: config(`[]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "enabled.#", "0"),
					func(*terraform.State) error { return stored() },
				),
			},
		},
	})
}
