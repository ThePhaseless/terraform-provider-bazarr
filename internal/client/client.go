// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

// Package client talks to the Bazarr API.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Paths of the Bazarr API.
const (
	SettingsPath  = "/api/system/settings"
	LanguagesPath = "/api/system/languages"
	ProfilesPath  = "/api/system/languages/profiles"
)

// Client is an HTTP client for the Bazarr API.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
	// Bazarr reloads every setting from disk when it rejects one write, which
	// drops what a write running beside it has not saved yet.
	writes sync.Mutex
}

// NewClient creates a new Bazarr API client.
func NewClient(baseURL, apiKey string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			// Following a redirect turns a POST into a GET and sends the API key along.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// GetSection returns the settings Bazarr holds in section, by key.
func (c *Client) GetSection(ctx context.Context, section string) (map[string]json.RawMessage, error) {
	var settings map[string]json.RawMessage
	if err := c.Get(ctx, SettingsPath, &settings); err != nil {
		return nil, err
	}
	var values map[string]json.RawMessage
	if raw, ok := settings[section]; ok {
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, fmt.Errorf("reading the Bazarr settings section %s: %w", section, err)
		}
	}
	return values, nil
}

// Version returns the version Bazarr reports, or nothing when it does not
// answer in time: the status call waits for Sonarr and Radarr.
func (c *Client) Version(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var status struct {
		Data struct {
			Version string `json:"bazarr_version"`
		} `json:"data"`
	}
	if err := c.Get(ctx, "/api/system/status", &status); err != nil {
		return ""
	}
	return status.Data.Version
}

// Get reads the JSON document at path into out.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	body, err := c.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("reading the response to GET %s: %w", path, err)
	}
	return nil
}

// Post sends form to path. A settings form holds only the settings to change.
//
// Bazarr saves first and then acts on the change, which can take longer than
// the timeout: it does not answer while it waits for a Sonarr or Radarr it
// cannot reach. A timeout is therefore no error, and every caller must read back
// what it wrote.
func (c *Client) Post(ctx context.Context, path string, form url.Values) error {
	c.writes.Lock()
	defer c.writes.Unlock()
	return c.post(ctx, path, form)
}

func (c *Client) post(ctx context.Context, path string, form url.Values) error {
	_, err := c.send(ctx, http.MethodPost, path, strings.NewReader(form.Encode()))
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return nil
	}
	return err
}

// ChangeProfiles replaces the language profiles with what change makes of them.
// Bazarr takes only the whole list and deletes the profiles missing from it, so
// nothing else may write between the read and the write.
func (c *Client) ChangeProfiles(ctx context.Context, change func([]Profile) ([]Profile, error)) error {
	c.writes.Lock()
	defer c.writes.Unlock()
	var profiles []Profile
	if err := c.Get(ctx, ProfilesPath, &profiles); err != nil {
		return err
	}
	profiles, err := change(profiles)
	if err != nil {
		return err
	}
	// An enhanced profile is read with its groups beside the items and written
	// with them inside.
	written := []Profile{}
	for _, profile := range profiles {
		if groups, ok := profile["groups"]; ok {
			profile = maps.Clone(profile)
			delete(profile, "groups")
			items, err := json.Marshal(map[string]json.RawMessage{"groups": groups})
			if err != nil {
				return err
			}
			profile["items"] = items
		}
		written = append(written, profile)
	}
	body, err := json.Marshal(written)
	if err != nil {
		return err
	}
	return c.post(ctx, SettingsPath, url.Values{"languages-profiles": {string(body)}})
}

// Profile is a language profile as Bazarr returns it. It is kept raw, so a
// field the provider does not know survives a write.
type Profile map[string]json.RawMessage

func (c *Client) send(ctx context.Context, method, path string, form io.Reader) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, form)
	if err != nil {
		return nil, fmt.Errorf("creating %s request for %s: %w", method, path, err)
	}
	req.Header.Set("X-API-KEY", c.apiKey)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing %s request for %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading the response to %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		status := fmt.Sprint(resp.StatusCode)
		if location := resp.Header.Get("Location"); location != "" {
			status += " (redirect to " + location + ")"
		}
		// Bazarr's message ends with the rejected value, which may be a secret.
		message, _, _ := strings.Cut(strings.TrimSpace(string(body)), " but it is ")
		return nil, fmt.Errorf("%s %s returned status %s: %s", method, path, status, message)
	}
	return body, nil
}
