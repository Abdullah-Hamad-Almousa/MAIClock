// Package app wires MAIClock's subsystems together and owns the process
// entry logic used by cmd/app.
//
// Phase 1 (scaffold) only provides command-line parsing and version output.
// The daemon, tray, IPC and GUI lifecycle are added in later phases.
package app

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

const (
	// Name is the user-facing application name.
	Name = "MAIClock"
	// ExeName is the executable name produced by the build commands.
	ExeName = "maiclock"
)

// version is overridden at link time:
//
//	-ldflags "-X maiclock/internal/app.version=1.2.3"
var version = "dev"

// Version reports the build version.
func Version() string { return version }

// Run parses args (excluding the program name) and returns a process exit
// code. It writes normal output to stdout and diagnostics to stderr.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(ExeName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: %s [flags]\n\nFlags:\n", ExeName)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", ExeName, fs.Arg(0))
		fs.Usage()
		return 2
	}

	if *showVersion {
		fmt.Fprintf(stdout, "%s %s\n", Name, version)
		return 0
	}

	fmt.Fprintf(stderr, "%s %s: scaffold build; the clock daemon and window are not implemented yet.\n", Name, version)
	return 0
}
