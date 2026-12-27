// Package ui is the built page.
//
//archcheck:ports-only it only embeds files
package ui

import "embed"

// Dist holds only .gitkeep until the page is built, so Go work needs no build of it.
//
//go:embed all:dist
var Dist embed.FS
