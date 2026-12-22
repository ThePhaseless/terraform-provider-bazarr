// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

func TestAccNotification(t *testing.T) {
	const address = "bazarr_notification.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			stored, err := (&notificationResource{client: testAccClient()}).find(t.Context(), "Discord")
			if err == nil && (stored == nil || stored.URL != nil || stored.Enabled) {
				t.Error("Discord is still on or holds its URL after the destroy")
			}
			return err
		},
		Steps: []resource.TestStep{
			{
				Config: `
resource "bazarr_notification" "test" {
  name = "Nope"
  url  = "discord://1/2"
}
`,
				ExpectError: regexp.MustCompile(`no notification service "Nope"`),
			},
			{
				Config: `
resource "bazarr_notification" "test" {
  name = "Discord"
  url  = "discord://1/2"
}
`,
				Check: resource.TestCheckResourceAttr(address, "enabled", "true"),
			},
			{
				Config: `
resource "bazarr_notification" "test" {
  name    = "Discord"
  url     = "discord://1/2?a=ż&b=%20"
  enabled = false
}
`,
				Check: resource.TestCheckResourceAttr(address, "enabled", "false"),
			},
			{
				ResourceName:                         address,
				ImportState:                          true,
				ImportStateId:                        "Discord",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "name",
			},
		},
	})
}

// A POST that times out is no error, so the resource must notice by itself that
// Bazarr did not take the change, and keep the URL out of the message.
func TestUnitNotificationIgnored(t *testing.T) {
	t.Parallel()

	var forms []url.Values
	s := server(t, "notifications", &forms, `{"providers": [{"name": "Discord", "enabled": true, "url": "discord://old"}]}`)
	r := &notificationResource{client: client.NewClient(s.URL, "key")}
	address := "discord://new"
	for _, want := range []apiNotification{
		{Name: "Discord", URL: &address, Enabled: true},
		{Name: "Discord"},
	} {
		err := r.save(t.Context(), want)
		if err == nil || !strings.Contains(err.Error(), "does not hold the new values") || strings.Contains(err.Error(), "discord://") {
			t.Errorf("save() = %v, want an error without the URL", err)
		}
	}
	if len(forms) != 2 || forms[1].Get("notifications-providers") != `{"name":"Discord","url":null,"enabled":false}` {
		t.Errorf("forms = %v", forms)
	}
}
