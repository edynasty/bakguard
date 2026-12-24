package appservice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/version"
)

// UpdateCheckResponse reports the outcome of checking GitHub Releases for a newer version.
type UpdateCheckResponse struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	Status          string `json:"status"` // "up_to_date" | "update_available" | "no_releases" | "error"
	ReleaseURL      string `json:"release_url,omitempty"`
	PublishedAt     string `json:"published_at,omitempty"`
	ReleaseNotes    string `json:"release_notes,omitempty"`
	Error           string `json:"error,omitempty"`
}

// GetVersionInfo returns build and version metadata for BakGuard.
func (s *Service) GetVersionInfo() version.Info {
	return version.Current()
}

// CheckForUpdates queries GitHub Releases (respecting configured proxy) for the latest BakGuard release.
func (s *Service) CheckForUpdates(ctx context.Context) (*UpdateCheckResponse, error) {
	cur := version.Current().Version
	res := &UpdateCheckResponse{
		CurrentVersion: cur,
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, version.LatestReleaseAPI, nil)
	if err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res, nil
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "BakGuard/"+cur)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res, nil
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		res.Status = "no_releases"
		res.ReleaseURL = version.RepoURL + "/releases"
		return res, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Status = "error"
		res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return res, nil
	}

	var gh struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&gh); err != nil {
		res.Status = "error"
		res.Error = err.Error()
		return res, nil
	}

	latest := strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v")
	if latest == "" {
		res.Status = "no_releases"
		res.ReleaseURL = version.RepoURL + "/releases"
		return res, nil
	}
	res.LatestVersion = latest
	res.ReleaseURL = strings.TrimSpace(gh.HTMLURL)
	if res.ReleaseURL == "" {
		res.ReleaseURL = version.RepoURL + "/releases"
	}
	res.PublishedAt = strings.TrimSpace(gh.PublishedAt)
	notes := strings.TrimSpace(gh.Body)
	if len(notes) > 1200 {
		notes = notes[:1200] + "…"
	}
	res.ReleaseNotes = notes

	if version.CompareSemver(cur, latest) < 0 {
		res.UpdateAvailable = true
		res.Status = "update_available"
	} else {
		res.Status = "up_to_date"
	}
	return res, nil
}
