// Command maiclock is the MAIClock entry point. Build it with
// `make build` (or `go build -o bin/maiclock ./cmd/app`) so the executable is
// named maiclock.
package main

import (
	"os"

	"maiclock/internal/app"
)

func main() {
	os.Exit(app.Run(os.Args[1:], os.Stdout, os.Stderr))
}
