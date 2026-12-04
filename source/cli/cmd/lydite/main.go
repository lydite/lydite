package main

import (
	"os"

	"lydite/lydite/internal/app"
)

// version is overridden at release via -ldflags "-X main.version=<tag>".
var version = "dev"

func main() {
	os.Exit(app.Run(version))
}
