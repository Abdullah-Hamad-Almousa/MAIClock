//go:build (linux || freebsd || darwin) && (!cgo || nogioapp)

package ui

import (
	"context"
	"fmt"
	"os"
)

func runWindowPlatform(ctx context.Context, cfg ClientConfig) error {
	fmt.Fprintln(os.Stderr, "maiclock: built without CGo Gio window driver; running headless IPC client")
	return runHeadlessIPC(ctx, cfg)
}
