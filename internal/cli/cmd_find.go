package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/spf13/cobra"
)

type findOutput struct {
	Snapshots []catalog.SnapshotSummary `json:"snapshots"`
	Count     int                       `json:"count"`
}

type showOutput struct {
	*cas.ManifestV1
	HasLocalBlobs bool     `json:"has_local_blobs"`
	Remotes       []string `json:"remotes,omitempty"`
}

func newFindCmd(app *appContext) *cobra.Command {
	var (
		pathFilter  string
		project     string
		host        string
		actor       string
		tag         string
		classStr    string
		contentHash string
		remote      string
		sinceStr    string
		untilStr    string
		limit       int
	)

	cmd := &cobra.Command{
		Use:   "find [query]",
		Short: "Search local and synced remote-only snapshots in the catalog",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := app.resolvePaths()
			if err != nil {
				return err
			}
			cat, err := catalog.Open(paths.CatalogDB)
			if err != nil {
				return fmt.Errorf("open catalog: %w", err)
			}
			defer func() { _ = cat.Close() }()

			var q catalog.FindQuery
			if len(args) > 0 {
				q.Query = args[0]
			}
			if trimmed := strings.TrimSpace(pathFilter); trimmed != "" {
				if strings.ContainsAny(trimmed, "*?[") {
					q.PathGlob = trimmed
				} else {
					q.PathPrefix = trimmed
				}
			}
			q.Project = strings.TrimSpace(project)
			q.HostID = strings.TrimSpace(host)
			q.Actor = strings.TrimSpace(actor)
			q.Tag = strings.TrimSpace(tag)
			q.ContentHash = strings.TrimSpace(contentHash)
			q.Remote = strings.TrimSpace(remote)
			q.Limit = limit

			if strings.TrimSpace(classStr) != "" {
				rc, err := cas.ParseRetentionClass(classStr)
				if err != nil {
					return err
				}
				q.RetentionClass = rc
			}
			now := time.Now().UTC()
			if strings.TrimSpace(sinceStr) != "" {
				t, err := parseTimeFlexible(sinceStr, now)
				if err != nil {
					return fmt.Errorf("invalid --since: %w", err)
				}
				q.Since = t
			}
			if strings.TrimSpace(untilStr) != "" {
				t, err := parseTimeFlexible(untilStr, now)
				if err != nil {
					return fmt.Errorf("invalid --until: %w", err)
				}
				q.Until = t
			}

			items, err := cat.Find(q)
			if err != nil {
				return err
			}
			if items == nil {
				items = []catalog.SnapshotSummary{}
			}
			return renderSnapshotList(cmd, app, items)
		},
	}

	f := cmd.Flags()
	f.StringVar(&pathFilter, "path", "", "filter by source path prefix or glob")
	f.StringVar(&project, "project", "", "filter by project name")
	f.StringVar(&host, "host", "", "filter by host_id")
	f.StringVar(&actor, "actor", "", "filter by actor")
	f.StringVar(&tag, "tag", "", "filter by tag")
	f.StringVar(&classStr, "class", "", "filter by retention class")
	f.StringVar(&contentHash, "hash", "", "filter by content_hash")
	f.StringVar(&remote, "remote", "", "filter by synced remote name")
	f.StringVar(&sinceStr, "since", "", "filter snapshots created at/after timestamp or lookback (e.g. 7d, 2026-12-01)")
	f.StringVar(&untilStr, "until", "", "filter snapshots created at/before timestamp")
	f.IntVar(&limit, "limit", 50, "maximum number of results")
	return cmd
}

func newListCmd(app *appContext) *cobra.Command {
	var (
		project  string
		host     string
		actor    string
		tag      string
		classStr string
		remote   string
		limit    int
	)

	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List recent snapshots in the catalog",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := app.resolvePaths()
			if err != nil {
				return err
			}
			cat, err := catalog.Open(paths.CatalogDB)
			if err != nil {
				return fmt.Errorf("open catalog: %w", err)
			}
			defer func() { _ = cat.Close() }()

			q := catalog.FindQuery{
				Project: strings.TrimSpace(project),
				HostID:  strings.TrimSpace(host),
				Actor:   strings.TrimSpace(actor),
				Tag:     strings.TrimSpace(tag),
				Remote:  strings.TrimSpace(remote),
				Limit:   limit,
			}
			if strings.TrimSpace(classStr) != "" {
				rc, err := cas.ParseRetentionClass(classStr)
				if err != nil {
					return err
				}
				q.RetentionClass = rc
			}

			items, err := cat.Find(q)
			if err != nil {
				return err
			}
			if items == nil {
				items = []catalog.SnapshotSummary{}
			}
			return renderSnapshotList(cmd, app, items)
		},
	}

	f := cmd.Flags()
	f.StringVar(&project, "project", "", "filter by project name")
	f.StringVar(&host, "host", "", "filter by host_id")
	f.StringVar(&actor, "actor", "", "filter by actor")
	f.StringVar(&tag, "tag", "", "filter by tag")
	f.StringVar(&classStr, "class", "", "filter by retention class")
	f.StringVar(&remote, "remote", "", "filter by synced remote name")
	f.IntVar(&limit, "limit", 50, "maximum number of results")
	return cmd
}

func renderSnapshotList(cmd *cobra.Command, app *appContext, items []catalog.SnapshotSummary) error {
	if app.jsonOut {
		return writeJSON(cmd.OutOrStdout(), findOutput{
			Snapshots: items,
			Count:     len(items),
		}, app.secrets)
	}
	if app.quiet {
		return nil
	}
	if len(items) == 0 {
		writeLine(cmd.OutOrStdout(), app.secrets, "No snapshots found.")
		return nil
	}
	for _, s := range items {
		loc := "local"
		if !s.HasLocalBlobs {
			loc = "remote-only"
		}
		writeLine(cmd.OutOrStdout(), app.secrets, "%s  %s  [%s/%s]  %s  (%s)",
			s.SnapshotID,
			s.CreatedAt.Format(time.RFC3339),
			s.RetentionClass,
			loc,
			s.SourcePath,
			s.Reason,
		)
	}
	return nil
}

func newShowCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <snapshot-id>",
		Short: "Display detailed manifest metadata for a snapshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			id := strings.TrimSpace(args[0])

			paths, err := app.resolvePaths()
			if err != nil {
				return err
			}
			cat, err := catalog.Open(paths.CatalogDB)
			if err != nil {
				return fmt.Errorf("open catalog: %w", err)
			}
			defer func() { _ = cat.Close() }()

			m, hasLocal, remotes, err := cat.GetSnapshot(id)
			if err != nil {
				if !errors.Is(err, catalog.ErrNotFound) {
					return err
				}
				// Fallback: try reading directly from local CAS repo if catalog missed it.
				_, _, repo, _, _, cleanup, openErr := openLocalVaultAndCatalog(ctx, app, false)
				if openErr != nil {
					return err
				}
				defer cleanup()
				keys, listErr := repo.ListManifestKeys(ctx)
				if listErr != nil {
					return err
				}
				suffix := "/" + id + ".json"
				for _, k := range keys {
					if strings.HasSuffix(k.Key, suffix) {
						m, err = repo.GetManifestByKey(ctx, k.Key)
						if err == nil {
							hasLocal = true
							break
						}
					}
				}
				if m == nil {
					return err
				}
			}

			out := showOutput{
				ManifestV1:    m,
				HasLocalBlobs: hasLocal,
				Remotes:       remotes,
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Snapshot: %s", m.SnapshotID)
				writeLine(cmd.OutOrStdout(), app.secrets, "Created:  %s (host=%s, actor=%s, origin=%s)", m.CreatedAt.Format(time.RFC3339), m.HostID, m.Actor, m.Origin)
				writeLine(cmd.OutOrStdout(), app.secrets, "Source:   %s (%s, %d file(s), %d bytes)", m.SourcePath, m.SourceType, m.FileCount, m.TotalSize)
				writeLine(cmd.OutOrStdout(), app.secrets, "Class:    %s  Sensitive: %v  LocalBlobs: %v", m.RetentionClass, m.Sensitive, hasLocal)
				if len(remotes) > 0 {
					writeLine(cmd.OutOrStdout(), app.secrets, "Remotes:  %s", strings.Join(remotes, ", "))
				}
				if m.Reason != "" {
					writeLine(cmd.OutOrStdout(), app.secrets, "Reason:   %s", m.Reason)
				}
			}
			return nil
		},
	}
	return cmd
}
