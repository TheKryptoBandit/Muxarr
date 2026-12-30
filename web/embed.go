package web

import "embed"

// DistFS embeds the compiled Vite/React Web UI directly inside the Muxarr binary.
//
//go:embed all:dist
var DistFS embed.FS
