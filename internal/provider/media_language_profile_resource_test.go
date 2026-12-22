// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/ThePhaseless/terraform-provider-bazarr/internal/client"
)

// TestAccMediaLanguageProfile needs the series and the movie of
// scripts/seed_media.py.
func TestAccMediaLanguageProfile(t *testing.T) {
	const series, movie = "bazarr_series_language_profile.test", "bazarr_movie_language_profile.test"
	config := func(seriesProfile, movieProfile string) string {
		return `
resource "bazarr_language_profile" "test" {
  name      = "Assigned"
  languages = [{ language = "pl" }]
}

resource "bazarr_series_language_profile" "test" {
  series_id  = 11
  profile_id = ` + seriesProfile + `
}

resource "bazarr_movie_language_profile" "test" {
  movie_id   = 21
  profile_id = ` + movieProfile + `
}
`
	}
	const profile = "bazarr_language_profile.test.id"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			c := testAccClient()
			for path, id := range map[string]string{"/api/series?seriesid[]=11": "series", "/api/movies?radarrid[]=21": "movie"} {
				var found struct {
					Data []struct {
						ProfileID *int64 `json:"profileId"`
					} `json:"data"`
				}
				if err := c.Get(t.Context(), path, &found); err != nil {
					return err
				}
				if len(found.Data) != 1 || found.Data[0].ProfileID != nil {
					t.Errorf("the %s still has a profile after the destroy: %v", id, found)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config(profile, "null"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(series, "profile_id", "bazarr_language_profile.test", "id"),
					resource.TestCheckNoResourceAttr(movie, "profile_id"),
				),
			},
			{
				Config: config("null", profile),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(series, "profile_id"),
					resource.TestCheckResourceAttrPair(movie, "profile_id", "bazarr_language_profile.test", "id"),
				),
			},
			{ResourceName: movie, ImportState: true, ImportStateId: "21", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "movie_id"},
			{Config: config(profile, profile)},
			{ResourceName: series, ImportState: true, ImportStateId: "11", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "series_id"},
			{Config: config(profile, "999"), ExpectError: regexp.MustCompile("no language profile 999")},
			{Config: config(profile, profile)},
			{Config: `
resource "bazarr_series_language_profile" "unknown" {
  series_id = 99
}
`, ExpectError: regexp.MustCompile("no series 99")},
			{Config: `
resource "bazarr_movie_language_profile" "unknown" {
  movie_id = 99
}
`, ExpectError: regexp.MustCompile("no movie 99")},
		},
	})
}

// A POST that times out is no error, so the resource must notice by itself that
// Bazarr did not take the profile.
func TestUnitMediaLanguageProfileIgnored(t *testing.T) {
	t.Parallel()

	var posted url.Values
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			_ = r.ParseForm()
			posted = r.PostForm
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == client.ProfilesPath:
			_, _ = w.Write([]byte(`[{"profileId": 2}, {"profileId": 3}]`))
		default:
			_, _ = w.Write([]byte(`{"data": [{"profileId": 2}]}`))
		}
	}))
	t.Cleanup(s.Close)
	r := &mediaLanguageProfileResource{kind: "series", path: "/api/series", param: "seriesid", client: client.NewClient(s.URL, "key")}
	for value, profile := range map[string]types.Int64{"3": types.Int64Value(3), "null": types.Int64Null()} {
		err := r.assign(t.Context(), 11, profile)
		if err == nil || !strings.Contains(err.Error(), "does not have the new language profile") {
			t.Errorf("assign(%s) = %v, want an error", profile, err)
		}
		if posted.Get("profileid") != value || posted.Get("seriesid") != "11" {
			t.Errorf("assign(%s) sent %v", profile, posted)
		}
	}
}
