package main

import (
	"os"

	"lydite/lydite/internal/app"
)

// version, commit and date are set at release via -ldflags
// "-X main.version=<tag> -X main.commit=<sha> -X main.date=<time>". An empty
// commit or date is read from the build's own VCS stamp instead.
var (
	version = "dev"
	commit  string
	date    string
)

func main() {
	os.Exit(app.Run(version, commit, date))
}
