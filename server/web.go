//go:build dashboard

package main

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web/dist
var dist embed.FS

func assets() http.Handler {
	root, _ := fs.Sub(dist, "web/dist")
	return http.FileServer(http.FS(root))
}
