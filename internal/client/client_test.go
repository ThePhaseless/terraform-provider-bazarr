// Copyright ThePhaseless 2026
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPostSendsAForm(t *testing.T) {
	t.Parallel()

	var got *http.Request
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	err := NewClient(server.URL+"/bazarr/", "key").Post(t.Context(), SettingsPath, url.Values{"settings-general-enabled_providers": {"a", "b"}, "settings-general-minimum_score": {"85"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/bazarr/api/system/settings" || got.Header.Get("X-API-KEY") != "key" || got.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Errorf("request = %s %s with headers %v", got.Method, got.URL.Path, got.Header)
	}
	if want := "settings-general-enabled_providers=a&settings-general-enabled_providers=b&settings-general-minimum_score=85"; string(body) != want {
		t.Errorf("body = %s, want %s", body, want)
	}
}

func TestErrorNamesStatusAndReasonWithoutTheValue(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `"general.minimum_score must lte 100 but it is 444"`, http.StatusNotAcceptable)
	}))
	defer server.Close()

	_, err := NewClient(server.URL, "key").GetSection(t.Context(), "general")
	if err == nil || !strings.Contains(err.Error(), "406") || !strings.Contains(err.Error(), "lte 100") || strings.Contains(err.Error(), "444") {
		t.Errorf("error = %v, want the status and Bazarr's reason without the value", err)
	}
}

func TestPostDoesNotFollowARedirect(t *testing.T) {
	t.Parallel()

	target := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect target got %s with headers %v", r.Method, r.Header)
	}))
	defer target.Close()
	server := httptest.NewServer(http.RedirectHandler(target.URL+"/login", http.StatusMovedPermanently))
	defer server.Close()

	err := NewClient(server.URL, "key").Post(t.Context(), SettingsPath, url.Values{"settings-general-minimum_score": {"85"}})
	if err == nil || !strings.Contains(err.Error(), "301") || !strings.Contains(err.Error(), target.URL+"/login") {
		t.Errorf("error = %v, want the status and the redirect target", err)
	}
}

// Bazarr saves the settings and then never answers when it cannot reach Sonarr.
func TestOnlyAPostMayTimeOut(t *testing.T) {
	t.Parallel()

	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-stop
	}))
	defer server.Close()
	defer close(stop)

	c := NewClient(server.URL, "key")
	c.httpClient.Timeout = 50 * time.Millisecond
	if err := c.Post(t.Context(), SettingsPath, url.Values{"settings-general-use_sonarr": {"true"}}); err != nil {
		t.Errorf("Post() = %v, want no error for a timeout", err)
	}
	if _, err := c.GetSection(t.Context(), "general"); err == nil {
		t.Error("GetSection() returned no error for a timeout")
	}
}

func TestPostReportsAnUnreachableServer(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(nil)
	server.Close()
	if err := NewClient(server.URL, "key").Post(t.Context(), SettingsPath, url.Values{}); err == nil {
		t.Error("Post() returned no error for a refused connection")
	}
}

func TestChangeProfilesKeepsTheOthers(t *testing.T) {
	t.Parallel()

	var form url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == ProfilesPath {
			_, _ = io.WriteString(w, `[
				{"profileId": 7, "name": "Basic", "items": [{"id": 3, "language": "en"}], "newField": {"a": 1.50}},
				{"profileId": 9, "name": "Enhanced", "items": [{"id": 1, "language": "pl"}], "groups": [{"id": 1, "items": [{"id": 1, "language": "pl"}]}]}
			]`)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != SettingsPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		form = r.PostForm
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	c := NewClient(server.URL, "key")

	refused := errors.New("refused")
	if err := c.ChangeProfiles(t.Context(), func([]Profile) ([]Profile, error) { return nil, refused }); !errors.Is(err, refused) || form != nil {
		t.Errorf("ChangeProfiles() = %v and sent %v, want the error of the change and no write", err, form)
	}

	err := c.ChangeProfiles(t.Context(), func(profiles []Profile) ([]Profile, error) {
		return append(profiles, Profile{"profileId": json.RawMessage("10")}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"items":[{"id":3,"language":"en"}],"name":"Basic","newField":{"a":1.50},"profileId":7},` +
		`{"items":{"groups":[{"id":1,"items":[{"id":1,"language":"pl"}]}]},"name":"Enhanced","profileId":9},{"profileId":10}]`
	if got := form.Get("languages-profiles"); got != want {
		t.Errorf("languages-profiles = %s, want %s", got, want)
	}

	// Deleting the last profile sends an empty list, since Bazarr ignores null.
	if err := c.ChangeProfiles(t.Context(), func([]Profile) ([]Profile, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if got := form.Get("languages-profiles"); got != "[]" {
		t.Errorf("languages-profiles = %s, want []", got)
	}
}
