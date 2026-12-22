variable "bazarr_password" {
  type      = string
  sensitive = true
}

resource "bazarr_auth_configuration" "example" {
  type     = "form"
  username = "admin"
  password = var.bazarr_password
}
