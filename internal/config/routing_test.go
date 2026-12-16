package config

import (
	"slices"
	"testing"
)

func TestResolveRouteRulesAndDefaults(t *testing.T) {
	cfg := Default(Paths{VaultDir: "/tmp/vault"})
	cfg.Defaults.PrimaryTarget = "aio-sftp"
	cfg.SetKeepLocalCopy(false)
	cfg.Defaults.AutoSyncRemotes = []string{"aio-sftp", "google-drive"}
	cfg.RoutingRules = []RoutingRule{
		{
			ID:            "r-sensitive",
			Name:          "Sensitive to private AIO only",
			Enabled:       true,
			SensitiveOnly: true,
			Target:        "aio-sftp",
			KeepLocalCopy: false,
		},
		{
			ID:             "r-archive",
			Name:           "Archive to Google Drive",
			Enabled:        true,
			RetentionClass: "archive",
			Target:         "google-drive",
			KeepLocalCopy:  true,
			ReplicateTo:    []string{"aio-sftp"},
		},
		{
			ID:            "r-nginx",
			Name:          "Nginx configs to NAS",
			Enabled:       true,
			PathGlob:      "**/nginx/**",
			Target:        "nas-webdav",
			KeepLocalCopy: false,
		},
		{
			ID:            "r-disabled",
			Name:          "Disabled rule",
			Enabled:       false,
			PathGlob:      "**/*",
			Target:        "local",
			KeepLocalCopy: true,
		},
	}

	// 1. Sensitive rule matches first and skips local copy & cloud replication.
	d1 := cfg.ResolveRoute(RouteInput{
		Path:           "/app/.env.production",
		RetentionClass: "working",
		Sensitive:      true,
	})
	if d1.RuleID != "r-sensitive" || d1.PrimaryTarget != "aio-sftp" || d1.KeepLocalCopy || len(d1.ReplicateTo) != 0 {
		t.Fatalf("unexpected sensitive route: %+v", d1)
	}

	// 2. Archive rule matches and replicates to aio-sftp while keeping local copy.
	d2 := cfg.ResolveRoute(RouteInput{
		Path:           "/work/release.sql",
		RetentionClass: "archive",
	})
	if d2.RuleID != "r-archive" || d2.PrimaryTarget != "google-drive" || !d2.KeepLocalCopy || !slices.Equal(d2.ReplicateTo, []string{"aio-sftp"}) {
		t.Fatalf("unexpected archive route: %+v", d2)
	}

	// 3. Glob rule matches nested path.
	d3 := cfg.ResolveRoute(RouteInput{
		Path:           "/etc/nginx/conf.d/app.conf",
		RetentionClass: "working",
	})
	if d3.RuleID != "r-nginx" || d3.PrimaryTarget != "nas-webdav" || d3.KeepLocalCopy {
		t.Fatalf("unexpected glob route: %+v", d3)
	}

	// 4. Unmatched falls back to global PrimaryTarget + KeepLocalCopy=false + deduped AutoSyncRemotes.
	d4 := cfg.ResolveRoute(RouteInput{
		Path:           "/Users/me/notes.md",
		RetentionClass: "working",
	})
	if d4.RuleID != "" || d4.PrimaryTarget != "aio-sftp" || d4.KeepLocalCopy || !slices.Equal(d4.ReplicateTo, []string{"google-drive"}) {
		t.Fatalf("unexpected fallback route: %+v", d4)
	}
}
