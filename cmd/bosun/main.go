// Command bosun is the Bosun gateway for the Kubernetes API.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=<version>".
//
// Decision: inject the version with the linker instead of reading
// debug.BuildInfo, so that a build without VCS metadata (source tarball,
// Docker context without .git) still reports the release version.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes Bosun with the given arguments and returns the exit code.
//
// Decision: arguments and output streams are parameters so that tests drive
// the real entry point without spawning a process.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bosun", flag.ContinueOnError)
	// Decision: silence the flag package and print errors and usage ourselves,
	// because help goes to stdout but errors go to stderr (CLI-002, CLI-003).
	fs.SetOutput(io.Discard)
	showVersion := fs.Bool("version", false, "print the version and exit")

	// Decision: write errors on stdout and stderr are ignored (`_, _ =`): there
	// is no other channel to report them, and the exit code still tells the
	// caller what happened.
	usage := func(w io.Writer) {
		fs.SetOutput(w)
		_, _ = fmt.Fprintln(w, "Usage of bosun:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			// Spec: CLI-003
			usage(stdout)
			return 0
		}
		// Spec: CLI-002
		_, _ = fmt.Fprintln(stderr, err)
		usage(stderr)
		return 2
	}

	if *showVersion {
		// Spec: CLI-001
		_, _ = fmt.Fprintln(stdout, version)
		return 0
	}

	// Spec: CLI-002
	// Decision: the gateway is not implemented yet, so starting without a flag
	// is a usage error rather than a silent no-op.
	usage(stderr)
	return 2
}
