resource "bazarr_general_configuration" "example" {
  enabled_providers = [
    "animesubinfo",
    "animetosho",
    "embeddedsubtitles",
    "napiprojekt",
    "napisy24",
    "opensubtitlescom",
    "subvault",
    "yifysubtitles",
  ]
  minimum_score       = 85
  minimum_score_movie = 93
}
