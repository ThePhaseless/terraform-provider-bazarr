variable "opensubtitles_username" {
  type      = string
  sensitive = true
}

variable "opensubtitles_password" {
  type      = string
  sensitive = true
}

resource "bazarr_opensubtitlescom_configuration" "example" {
  username = var.opensubtitles_username
  password = var.opensubtitles_password
}
