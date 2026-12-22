variable "sonarr_api_key" {
  type      = string
  sensitive = true
}

resource "bazarr_sonarr_configuration" "example" {
  ip             = "sonarr"
  port           = 8989
  apikey         = var.sonarr_api_key
  only_monitored = true
}

# Bazarr connects as soon as use_sonarr is on, so the address comes first.
resource "bazarr_general_configuration" "example" {
  use_sonarr = true

  depends_on = [bazarr_sonarr_configuration.example]
}
