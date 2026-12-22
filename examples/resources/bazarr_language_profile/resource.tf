# Basic profile: wants Polish, and English unless the audio is English already.
# The search stops once Polish is found.
resource "bazarr_language_profile" "example" {
  name = "Polish, then English"
  languages = [
    { language = "pl" },
    { language = "en", type = "non_hi", include = "audio_exclude" },
  ]
  cutoff = 1

  # Destroying a profile takes it away from every series and movie that uses it.
  # Uncomment this to have Terraform refuse that.
  # lifecycle {
  #   prevent_destroy = true
  # }
}

# Enhanced profile: wants Polish, plus either English or German.
resource "bazarr_language_profile" "enhanced" {
  name = "Polish, plus English or German"
  groups = [
    { languages = [{ language = "pl" }] },
    {
      operator = "OR"
      languages = [
        { language = "en" },
        { language = "de" },
      ]
    },
  ]
  must_not_contain = ["machine translated"]
}
