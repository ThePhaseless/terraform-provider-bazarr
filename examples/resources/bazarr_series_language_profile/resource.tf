resource "bazarr_language_profile" "example" {
  name      = "English"
  languages = [{ language = "en" }]
}

resource "bazarr_series_language_profile" "example" {
  series_id  = 11 # the ID the series has in Sonarr
  profile_id = bazarr_language_profile.example.id
}
