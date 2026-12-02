// Package web holds the HTML templates that are compiled into the binary.
package web

import "embed"

// Templates contains base.html, the three pages and the partials directory.
//
// The //go:embed directive runs at build time: the files are packed into the
// binary as a read-only filesystem, so the deployed server needs no template
// files on disk. internal/web parses them at startup.
//
//go:embed templates
var Templates embed.FS
