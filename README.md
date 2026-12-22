# Terraform Provider for Bazarr

A [Terraform](https://www.terraform.io) provider for [Bazarr](https://www.bazarr.media/). It manages the settings in Bazarr's web UI, plus languages, language profiles and their assignments, and notifications.

## Resources

Each section of Bazarr's settings has a resource named `bazarr_<section>_configuration`. The UI spreads some sections over several pages, so one resource can appear in more than one row:

| UI page | Resources |
|---|---|
| Application: General | `bazarr_general_configuration`, `bazarr_auth_configuration`, `bazarr_proxy_configuration`, `bazarr_cors_configuration`, `bazarr_analytics_configuration` |
| Application: UI, Scheduler, Maintenance | `bazarr_general_configuration`, `bazarr_backup_configuration`, `bazarr_sonarr_configuration`, `bazarr_radarr_configuration`, `bazarr_log_configuration` |
| Library: Sonarr, Radarr | `bazarr_sonarr_configuration`, `bazarr_radarr_configuration`, `bazarr_general_configuration` for turning them on and for path mappings |
| Integrations: Plex, Jellyfin | `bazarr_plex_configuration`, `bazarr_jellyfin_configuration`, `bazarr_general_configuration` for turning them on |
| Languages | `bazarr_languages`, `bazarr_language_profile`, `bazarr_general_configuration` for language mappings and default profiles |
| Providers: Subtitles, Metadata, Advanced | `bazarr_general_configuration` for the lists of enabled providers and integrations, `bazarr_anidb_configuration`, and one resource for each subtitle provider that has settings, such as `bazarr_opensubtitlescom_configuration` |
| Providers: Translation, Protection | `bazarr_translator_configuration`, `bazarr_anticaptcha_configuration`, `bazarr_deathbycaptcha_configuration`, `bazarr_captchaai_configuration`, `bazarr_general_configuration` |
| Subtitles: Files, Search, Processing | `bazarr_general_configuration`, `bazarr_subsync_configuration` |
| Notifications | `bazarr_notification`, `bazarr_general_configuration` |
| Series and Movies: language profile | `bazarr_series_language_profile`, `bazarr_movie_language_profile` |

Each attribute of a settings resource has the name of the Bazarr key it sets, with `_` in place of a dot: `checker.blacklisted_providers` is `checker_blacklisted_providers`. [docs/resources/](docs/resources/) describes every resource and attribute.

### What is left out

| Left out | Reason |
|---|---|
| Bazarr's API key | The provider logs in with it, so a change would lock the provider out in the middle of an apply. To pin the key, set the environment variable `DYNACONF_AUTH__APIKEY` on the Bazarr server. |
| Plex sign-in and sign-out | They need a browser. Sign in from the UI first, then manage the server and libraries with `bazarr_plex_configuration`. |
| Plex webhooks | They belong to the plex.tv account and need Plex Pass. |
| PostgreSQL connection | Bazarr reads it before it starts, and the UI has no field for it. |
| Keys without a field in the UI, such as the old Plex address and Bazarr's own secret key | Bazarr manages them itself or no longer uses them. |
| Actions, such as searching, syncing, uploading or deleting subtitles, running tasks, restarting, and creating or restoring backups | They run once and have no state to manage. |

## Requirements

- [Terraform](https://developer.hashicorp.com/terraform/downloads) >= 1.0
- A running Bazarr server of the version the provider release supports. The release title names it, for example `v0.1.0 (Bazarr 1.6.3)`. Against another version the provider warns, and settings the two do not share fail or are ignored, so pick the provider release that matches your server.
- To build the provider, [Go](https://go.dev/doc/install) at or above the `go` line in `go.mod`. `make generate` needs the one in `tools/go.mod`, and also Python 3 and Terraform.

## Quick start

```hcl
terraform {
  required_providers {
    bazarr = {
      source = "ThePhaseless/bazarr"
    }
  }
}

variable "bazarr_api_key" {
  type      = string
  sensitive = true
}

variable "sonarr_api_key" {
  type      = string
  sensitive = true
}

variable "opensubtitles_username" {
  type      = string
  sensitive = true
}

variable "opensubtitles_password" {
  type      = string
  sensitive = true
}

provider "bazarr" {
  endpoint = "http://localhost:6767"
  api_key  = var.bazarr_api_key
}

resource "bazarr_languages" "main" {
  enabled = ["en", "pl"]
}

# Search for Polish and English subtitles, and stop once Polish ones are found.
resource "bazarr_language_profile" "polish" {
  name = "Polish, then English"
  languages = [
    { language = "pl" },
    { language = "en" },
  ]
  cutoff = 1
}

resource "bazarr_sonarr_configuration" "main" {
  ip     = "sonarr"
  port   = 8989
  apikey = var.sonarr_api_key
}

resource "bazarr_opensubtitlescom_configuration" "main" {
  username = var.opensubtitles_username
  password = var.opensubtitles_password
}

resource "bazarr_general_configuration" "main" {
  use_sonarr            = true
  serie_default_enabled = true
  serie_default_profile = bazarr_language_profile.polish.id
  enabled_providers     = ["opensubtitlescom", "embeddedsubtitles"]

  # Bazarr connects as soon as use_sonarr is on, so the address comes first.
  depends_on = [bazarr_sonarr_configuration.main]
}
```

The API key is in Bazarr under Settings > General > Security.

### Environment variables

An attribute left out of the provider block is read from the environment:

| Variable | Provider attribute |
|---|---|
| `BAZARR_ENDPOINT` | `endpoint`, the URL of the Bazarr server |
| `BAZARR_API_KEY` | `api_key` |

With both set, `provider "bazarr" {}` is enough.

## How the resources behave

### Settings

- Declare each `bazarr_<section>_configuration` and `bazarr_languages` at most once per server. Two copies would overwrite each other.
- An apply sends only the settings whose value differs from the one Bazarr has.
- A setting you leave out keeps the value Bazarr has, and that value shows up in the state. This also applies when you remove a setting from the configuration: Bazarr keeps the last value.
- A list is always the whole list. For example, providers enabled in Bazarr but missing from `enabled_providers` are disabled. Order matters only for path mappings, where Bazarr uses the first match.
- Applying a new resource takes over the existing settings and changes only the ones you set. Import it first if you want the plan to compare your configuration with the current values.

### Language profiles

- Each `bazarr_language_profile` manages one profile. Profiles made in the UI stay as they are, but do not edit profiles there during an apply, or the edit can be lost.
- Deleting a profile also clears it from every series and movie that uses it, managed by Terraform or not, and from the default profiles in `bazarr_general_configuration`. Set `prevent_destroy` on a profile you rely on.
- `bazarr_series_language_profile` and `bazarr_movie_language_profile` take the ID from Sonarr or Radarr. The apply fails for a series or movie Bazarr has not synced yet.

### Destroy

| Resource | What destroy does in Bazarr |
|---|---|
| `bazarr_<section>_configuration`, `bazarr_languages` | Nothing. The resource only leaves the state. |
| `bazarr_language_profile` | Deletes the profile. |
| `bazarr_series_language_profile`, `bazarr_movie_language_profile` | Leaves the series or movie without a profile. |
| `bazarr_notification` | Turns the notification off and removes its URL. |

### Import

A settings resource and `bazarr_languages` ignore the import ID, so any text works. The others need a real one:

```shell
terraform import bazarr_general_configuration.main general
terraform import bazarr_languages.main languages
terraform import bazarr_language_profile.polish 1         # profile ID
terraform import bazarr_series_language_profile.show 11   # Sonarr series ID
terraform import bazarr_movie_language_profile.film 21    # Radarr movie ID
terraform import bazarr_notification.discord Discord      # name in Bazarr's list
```

After importing `bazarr_auth_configuration`, a configured `password` shows as one update, because Bazarr returns only its hash.

### Secrets in the state

Usernames, email addresses, passwords, API keys, tokens, cookies and notification URLs are marked sensitive. Terraform hides them in its output but stores them in the state in clear text. The state holds every setting of a section you manage, so it also contains secrets you did not configure. Keep it somewhere private.

### Values to watch out for

- In a settings resource, text settings, list elements and both sides of a path mapping cannot be `true`, `false`, `None`, `null` or `undefined`, because Bazarr stores those as something else. List elements cannot be empty either.
- The same values cannot start with `@` followed by a lowercase word, because Bazarr's settings library runs such words as commands. The plan rejects `@format x` and also `@home`, while `@home1` and `@Home` pass.
- Bazarr turns some text that looks like a number into one, so the username `007` becomes `7`. The apply then fails, but Bazarr has already stored the changed value. A plain number such as `12345` works in some settings. Others, such as `instance_name` and the Sonarr and Radarr `apikey`, reject text made only of digits with "must is_type_of <class 'str'>".
- Path mappings cannot contain commas.
- A subtitle provider, integration or subtitle modification the provider does not know gives a warning, because a newer Bazarr may have it. Bazarr can ignore a misspelled name, so check the spelling.
- An unknown language code in `bazarr_language_profile` or `bazarr_languages` fails the apply before anything is written.
- A setting pinned on the Bazarr server by a `DYNACONF_*` environment variable cannot be changed. Configuring another value fails with "Bazarr Changed the Value".
- `ip`, `port` and `base_url` in `bazarr_general_configuration` take effect after Bazarr restarts. If they change its address, update the provider's `endpoint` too.
- Bazarr does not answer while it tries to reach a Sonarr or Radarr that is down or has the wrong address. The apply then takes about 30 seconds longer.

## Development

`make install` builds the provider and puts it in `$GOPATH/bin`. `make test` runs the unit tests, `make lint` runs golangci-lint, and `make generate` updates the settings table and `docs/`, which needs `python3`, Terraform and network access.

### The settings table

The settings resources are built from `internal/provider/settings.json`. `scripts/settings_table.py`, the first step of `make generate`, writes that file from the source of the Bazarr release pinned in [`supported_bazarr_version.env`](internal/provider/supported_bazarr_version.env). It takes the settings the web UI writes, with the types and allowed values from Bazarr's `config.py`. To read a local Bazarr checkout, which also works offline, pass it with `--src`:

```shell
python3 scripts/settings_table.py --src <checkout>
```

The only part of `settings.json` to edit by hand is the `description` fields, which the script keeps. A new setting starts with its label from the UI. Write descriptions in your own words: Bazarr is licensed under GPL-3.0 and this provider under MPL-2.0. `python3 scripts/settings_table_test.py` runs the script's tests.

### Acceptance tests

The acceptance tests overwrite Bazarr's settings. Never run them against a real server. Use the throwaway one from `docker-compose.yml`, which has a fixed API key and listens on port 6767 of the local machine. `scripts/seed_media.py` adds the series and the movie that the language profile tests need:

```shell
docker compose --env-file internal/provider/supported_bazarr_version.env up -d --wait
docker compose --env-file internal/provider/supported_bazarr_version.env exec -T bazarr python3 - < scripts/seed_media.py
export BAZARR_ENDPOINT=http://localhost:6767
export BAZARR_API_KEY=0123456789abcdef0123456789abcdef
make testacc
docker compose --env-file internal/provider/supported_bazarr_version.env down -v
```

## Versioning

Each provider release supports one Bazarr release. Renovate opens a PR when a new Bazarr image is out, `settings-regenerate.yaml` runs `make generate` on it, and the acceptance tests set every setting on the new Bazarr. The PR merges by itself when they pass.

The `bazarr-sync-release.yaml` workflow cuts a release when the supported version changes on `main`, or when a maintainer runs it from the Actions tab with Run workflow. It picks the release level from every commit since the last stable release. Pre-release tags such as `v0.11.0-rc1` don't count, and with no commit since that release it cuts nothing.

| Release | When |
|---|---|
| Major (**X**.0.0) | A breaking change once the provider is at 1.0 or later. The workflow stops, and a maintainer cuts the major by hand. |
| Minor (x.**Y**.0) | Support for a new Bazarr release, any `feat` commit, or a breaking change while the major is 0. |
| Patch (x.y.**Z**) | Everything else, such as fixes, docs, CI and chores. A patch never changes the supported Bazarr version. |

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/). A breaking change is a `type(scope)!:` subject or a `BREAKING CHANGE:` footer. In a squash merge, the PR title or any commit listed in the message body can carry `feat` or `!`.

The release step writes the supported Bazarr version and the settings and subtitle providers that came or went to `CHANGELOG.md`, so don't add those under Unreleased yourself.

### Releasing by hand

The workflow cuts nothing until there is a first tag, so a maintainer releases v0.1.0 by hand, and later every major. Start from an up-to-date `main`:

```shell
scripts/release_changelog.sh X.Y.Z "$(date -u +%F)"
git commit -m "chore: release vX.Y.Z" CHANGELOG.md
git tag vX.Y.Z
git push --atomic origin main vX.Y.Z
```

The pushed `v*` tag starts `release.yml`, which publishes the release.

### When a Bazarr bump stays open

1. Check out the PR's branch and run `python3 scripts/settings_table.py`. It stops with a message in two cases:
   - It names a setting it cannot place. If the setting belongs in the provider, change the script to cover it. Otherwise add it to `UNWRITTEN` in the script with a reason.
   - It names a breaking change, such as a setting that is gone or takes fewer values. Rerun it with `--allow-breaking` to accept the change.
2. Run `make generate`.
3. If the acceptance tests fail because a new setting needs a particular value, add one to `samples` in `internal/provider/sections_test.go`.
4. Commit as `feat!: ...` for a breaking change and as `feat: ...` otherwise, then push to the branch.
