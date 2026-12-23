package webui

import "embed"

// DistFS holds the compiled Vue SPA assets.
// Build the frontend into this directory before compiling the Go server:
//
//	cd web && npm run build
//
//go:embed all:dist
var DistFS embed.FS
