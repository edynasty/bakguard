package assets

import _ "embed"

// Embedded zero-CDN frontend assets for the local BakGuard Workbench (`bakguard ui`).
var (
	//go:embed index.html
	IndexHTML []byte

	//go:embed app.css
	AppCSS []byte

	//go:embed app.js
	AppJS []byte
)
