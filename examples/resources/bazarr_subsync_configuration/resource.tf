resource "bazarr_subsync_configuration" "example" {
  use_subsync = true
  engine      = "lapse"
  lapse_url   = "http://lapse.example:8080"
  force_audio = true
}
