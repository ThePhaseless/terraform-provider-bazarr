terraform {
  required_providers {
    bazarr = {
      source = "ThePhaseless/bazarr"
    }
  }
}

# Configure the provider using environment variables:
# BAZARR_ENDPOINT - The Bazarr server URL
# BAZARR_API_KEY  - The API key for authentication
provider "bazarr" {
  # The block can stay empty when both BAZARR_* env vars are set.
}
