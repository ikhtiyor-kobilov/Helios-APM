package main

import (
	"embed"
	"io/fs"
)

// webdist is the built console, compiled into the binary so a deployment is
// still one artefact.
//
// The directory is generated — `make console` writes it, and the image build
// does the same in its own stage — so in a fresh checkout it holds nothing but
// .gitkeep. That is why the pattern carries the all: prefix: without it a
// directory of only dot-files matches nothing and the build fails on a
// checkout that has never run the frontend build.
//
//go:embed all:webdist
var webdist embed.FS

// consoleAssets returns the console rooted at its index.html. The result is
// empty rather than an error when the bundle was never built; the console
// handler answers that case with instructions.
func consoleAssets() (fs.FS, error) { return fs.Sub(webdist, "webdist") }
