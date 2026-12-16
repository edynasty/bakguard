package ui

import "embed"

// Assets embeds the zero-CDN BakGuard Web UI static files.
//
//go:embed index.html app.css app.js
var Assets embed.FS
