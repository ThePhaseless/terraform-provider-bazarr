# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-22

### Added

- Provider for Bazarr, configured with `endpoint` and `api_key` or the `BAZARR_ENDPOINT` and `BAZARR_API_KEY` environment variables. It warns when the server runs another Bazarr version than the one the release supports.
- 50 `bazarr_<section>_configuration` resources with the 282 settings of Bazarr's web UI, such as `bazarr_general_configuration`, `bazarr_sonarr_configuration` and `bazarr_opensubtitlescom_configuration`. Settings left out keep the value Bazarr has. Secrets are stored in the Terraform state.
- `bazarr_languages`: the enabled languages.
- `bazarr_language_profile`: one language profile, basic or with language groups. Other profiles are left alone.
- `bazarr_series_language_profile` and `bazarr_movie_language_profile`: the language profile of a series or movie.
- `bazarr_notification`: one notification service and its URL.
- Releases that follow Bazarr: each new Bazarr release gets a provider release with its new settings, once the acceptance tests pass on it.

### Changed

- Supports Bazarr 1.6.3 (the version tested in CI).
