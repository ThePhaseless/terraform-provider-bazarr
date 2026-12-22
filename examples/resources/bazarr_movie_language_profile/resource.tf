resource "bazarr_language_profile" "example" {
  name      = "English"
  languages = [{ language = "en" }]
}

resource "bazarr_movie_language_profile" "example" {
  movie_id   = 21 # the ID the movie has in Radarr
  profile_id = bazarr_language_profile.example.id
}
