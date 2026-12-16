package appservice

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/cli"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/icloud"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	rclonestore "github.com/edynasty/bakguard/internal/store/rclone"
)

// ListLocationQuotas probes storage capacity in parallel for the local location and all registered connectors.
func (s *Service) ListLocationQuotas(ctx context.Context) ([]LocationQuota, error) {
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}

	results := make([]LocationQuota, len(cfg.Remotes)+1)
	var wg sync.WaitGroup

	// Local primary location
	wg.Add(1)
	go func() {
		defer wg.Done()
		vaultPath := strings.TrimSpace(cfg.Local.Path)
		if vaultPath == "" {
			vaultPath = paths.VaultDir
		}
		results[0] = probeLocalPathQuota("local", "local", expandTilde(vaultPath))
	}()

	// All remote/cloud locations in parallel with bounded timeout per probe
	for i, rc := range cfg.Remotes {
		i, rc := i, rc
		wg.Add(1)
		go func() {
			defer wg.Done()
			pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			results[i+1] = probeRemoteQuota(pCtx, rc, paths)
		}()
	}

	wg.Wait()
	return results, nil
}

// GetLocationQuota probes storage capacity for a single named location ("local" or connector name).
func (s *Service) GetLocationQuota(ctx context.Context, name string) (LocationQuota, error) {
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return LocationQuota{}, err
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.EqualFold(trimmed, "local") {
		vaultPath := strings.TrimSpace(cfg.Local.Path)
		if vaultPath == "" {
			vaultPath = paths.VaultDir
		}
		return probeLocalPathQuota("local", "local", expandTilde(vaultPath)), nil
	}
	rc, ok := cfg.GetRemote(trimmed)
	if !ok {
		return LocationQuota{}, fmt.Errorf("location %q is not registered", trimmed)
	}
	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return probeRemoteQuota(pCtx, rc, paths), nil
}

func probeLocalPathQuota(name, typ, dir string) LocationQuota {
	q := LocationQuota{
		Name:   name,
		Type:   typ,
		Source: "statfs",
	}
	if total, used, free, ok := statFSQuota(dir); ok {
		q.Supported = true
		q.TotalBytes = total
		q.UsedBytes = used
		q.FreeBytes = free
	}
	q.BakguardBytes = dirSizeBytes(dir)
	return q
}

func probeRemoteQuota(ctx context.Context, rc config.RemoteConfig, paths config.Paths) LocationQuota {
	rt := strings.ToLower(strings.TrimSpace(rc.Type))
	switch rt {
	case "local", "mount", "gdrive-sync", "onedrive-sync":
		return probeLocalPathQuota(rc.Name, rt, expandTilde(strings.TrimSpace(rc.Path)))

	case "icloud":
		target := expandTilde(strings.TrimSpace(rc.Path))
		if target == "" {
			if root, err := icloud.DiscoverRoot(""); err == nil {
				folder := strings.Trim(strings.TrimSpace(rc.Prefix), "/")
				if folder == "" {
					folder = "BakGuard"
				}
				target = filepath.Join(root, folder)
			}
		}
		q := probeLocalPathQuota(rc.Name, rt, target)
		q.Source = "icloud-volume"
		return q

	case "rclone":
		return probeRcloneQuota(ctx, rc)

	case "gdrive":
		return probeGDriveQuota(ctx, rc, paths)

	case "onedrive":
		return probeOneDriveQuota(ctx, rc, paths)

	case "webdav":
		return probeWebDAVQuota(ctx, rc, paths)

	default:
		// S3, SFTP, BakGuard Server: measure actual BakGuard CAS footprint via store.List
		return probeStoreFootprint(ctx, rc, paths)
	}
}

func probeRcloneQuota(ctx context.Context, rc config.RemoteConfig) LocationQuota {
	q := LocationQuota{
		Name:   rc.Name,
		Type:   "rclone",
		Source: "rclone-about",
	}
	bin := rclonestore.FindBinary()
	if bin == "" {
		q.Error = "rclone binary not found"
		return q
	}
	remoteSpec := strings.TrimSuffix(strings.TrimSpace(rc.RcloneRemote), ":") + ":"
	out, err := exec.CommandContext(ctx, bin, "about", remoteSpec, "--json").Output()
	if err == nil {
		var payload struct {
			Total   *int64 `json:"total"`
			Used    *int64 `json:"used"`
			Free    *int64 `json:"free"`
			Trashed *int64 `json:"trashed"`
		}
		if json.Unmarshal(out, &payload) == nil && payload.Total != nil && *payload.Total > 0 {
			q.Supported = true
			q.TotalBytes = *payload.Total
			if payload.Used != nil {
				q.UsedBytes = *payload.Used
			}
			if payload.Free != nil {
				q.FreeBytes = *payload.Free
			} else if q.TotalBytes > q.UsedBytes {
				q.FreeBytes = q.TotalBytes - q.UsedBytes
			}
		}
	}

	// Best-effort BakGuard subfolder footprint
	sub := strings.Trim(strings.TrimSpace(rc.Path), "/")
	if sub == "" {
		sub = strings.Trim(strings.TrimSpace(rc.Prefix), "/")
	}
	target := remoteSpec + sub
	sizeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if sizeOut, sizeErr := exec.CommandContext(sizeCtx, bin, "size", target, "--json").Output(); sizeErr == nil {
		var sz struct {
			Bytes int64 `json:"bytes"`
		}
		if json.Unmarshal(sizeOut, &sz) == nil {
			q.BakguardBytes = sz.Bytes
		}
	}
	return q
}

func probeGDriveQuota(ctx context.Context, rc config.RemoteConfig, paths config.Paths) LocationQuota {
	q := LocationQuota{
		Name:   rc.Name,
		Type:   "gdrive",
		Source: "gdrive-about",
	}
	tokenFile := resolveOAuthTokenFile(rc, paths)
	tok, err := gdrive.LoadToken(tokenFile)
	if err != nil {
		q.Error = "not signed in"
		return q
	}
	if !tok.Valid(time.Now()) {
		refreshed, rErr := gdrive.RefreshToken(ctx, gdrive.OAuthConfig{
			ClientID:     rc.ClientID,
			ClientSecret: rc.ClientSecret,
			Scope:        rc.Scope,
			TokenFile:    tokenFile,
		}, tok.RefreshToken)
		if rErr != nil {
			q.Error = "token expired"
			return q
		}
		tok = refreshed
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/drive/v3/about?fields=storageQuota", nil)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Do(req)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		q.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return q
	}
	var about struct {
		StorageQuota struct {
			Limit string `json:"limit"`
			Usage string `json:"usage"`
		} `json:"storageQuota"`
	}
	if err := json.Unmarshal(body, &about); err == nil {
		limit, _ := strconv.ParseInt(about.StorageQuota.Limit, 10, 64)
		usage, _ := strconv.ParseInt(about.StorageQuota.Usage, 10, 64)
		if limit > 0 {
			q.Supported = true
			q.TotalBytes = limit
			q.UsedBytes = usage
			if limit > usage {
				q.FreeBytes = limit - usage
			}
		}
	}
	return q
}

func probeOneDriveQuota(ctx context.Context, rc config.RemoteConfig, paths config.Paths) LocationQuota {
	q := LocationQuota{
		Name:   rc.Name,
		Type:   "onedrive",
		Source: "graph-drive-quota",
	}
	tokenFile := resolveOAuthTokenFile(rc, paths)
	tok, err := onedrive.LoadToken(tokenFile)
	if err != nil {
		q.Error = "not signed in"
		return q
	}
	if !tok.Valid(time.Now()) {
		refreshed, rErr := onedrive.RefreshToken(ctx, onedrive.OAuthConfig{
			ClientID:    rc.ClientID,
			AccountType: rc.AccountType,
			TenantID:    rc.TenantID,
			Scope:       rc.Scope,
			TokenFile:   tokenFile,
		}, tok.RefreshToken)
		if rErr != nil {
			q.Error = "token expired"
			return q
		}
		tok = refreshed
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://graph.microsoft.com/v1.0/me/drive?select=quota", nil)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err := (&http.Client{Timeout: 6 * time.Second}).Do(req)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		q.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return q
	}
	var drive struct {
		Quota struct {
			Total     int64 `json:"total"`
			Used      int64 `json:"used"`
			Remaining int64 `json:"remaining"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(body, &drive); err == nil && drive.Quota.Total > 0 {
		q.Supported = true
		q.TotalBytes = drive.Quota.Total
		q.UsedBytes = drive.Quota.Used
		q.FreeBytes = drive.Quota.Remaining
	}
	return q
}

func probeWebDAVQuota(ctx context.Context, rc config.RemoteConfig, paths config.Paths) LocationQuota {
	q := probeStoreFootprint(ctx, rc, paths)
	q.Source = "webdav-rfc4331"
	endpoint := strings.TrimSpace(rc.Endpoint)
	if endpoint == "" {
		return q
	}
	propBody := `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:quota-available-bytes/><D:quota-used-bytes/></D:prop></D:propfind>`
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", endpoint, strings.NewReader(propBody))
	if err != nil {
		return q
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	if rc.Username != "" {
		pw := ""
		if rc.PasswordEnv != "" {
			pw = os.Getenv(rc.PasswordEnv)
		}
		if pw == "" && rc.PasswordFile != "" {
			if raw, err := os.ReadFile(expandTilde(rc.PasswordFile)); err == nil {
				pw = strings.TrimSpace(string(raw))
			}
		}
		req.SetBasicAuth(rc.Username, pw)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return q
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return q
	}
	avail, used := parseDAVQuotaXML(data)
	if avail > 0 || used > 0 {
		q.Supported = true
		q.FreeBytes = avail
		q.UsedBytes = used
		q.TotalBytes = avail + used
	}
	return q
}

func parseDAVQuotaXML(data []byte) (avail, used int64) {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		local := strings.ToLower(se.Name.Local)
		if local == "quota-available-bytes" || local == "quota-used-bytes" {
			var txt string
			if err := dec.DecodeElement(&txt, &se); err == nil {
				val, _ := strconv.ParseInt(strings.TrimSpace(txt), 10, 64)
				if local == "quota-available-bytes" {
					avail = val
				} else {
					used = val
				}
			}
		}
	}
	return avail, used
}

func probeStoreFootprint(ctx context.Context, rc config.RemoteConfig, paths config.Paths) LocationQuota {
	q := LocationQuota{
		Name:   rc.Name,
		Type:   strings.ToLower(strings.TrimSpace(rc.Type)),
		Source: "cas-footprint",
	}
	st, err := cli.BuildStore(ctx, rc, paths)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	defer closeStoreIfCloser(st)
	objs, err := st.List(ctx, "")
	if err != nil {
		q.Error = err.Error()
		return q
	}
	var total int64
	for _, o := range objs {
		total += o.Size
	}
	q.BakguardBytes = total
	return q
}

func dirSizeBytes(root string) int64 {
	if strings.TrimSpace(root) == "" {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, iErr := d.Info(); iErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
