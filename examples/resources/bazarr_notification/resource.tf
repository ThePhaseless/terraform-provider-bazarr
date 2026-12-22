variable "discord_url" {
  description = "Apprise URL, such as discord://<webhook ID>/<webhook token>"
  type        = string
  sensitive   = true
}

resource "bazarr_notification" "example" {
  name = "Discord"
  url  = var.discord_url
}
