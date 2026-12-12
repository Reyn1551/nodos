package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var rawDist embed.FS

// DistFS exposes the built Vite SPA directory at root.
func DistFS() (fs.FS, error) {
	return fs.Sub(rawDist, "dist")
}
