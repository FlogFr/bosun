// Command bosun is the Bosun gateway for the Kubernetes API.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/FlogFr/bosun/internal/config"
	"github.com/FlogFr/bosun/internal/server"
)

// version is set at build time with -ldflags "-X main.version=<version>".
//
// Decision: inject the version with the linker instead of reading
// debug.BuildInfo, so that a build without VCS metadata (source tarball,
// Docker context without .git) still reports the release version.
var version = "dev"

func main() {
	// Spec: PROXY-020
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr, server.Options{})
	stop()
	os.Exit(code)
}

// run executes Bosun with the given arguments and returns the exit code.
//
// Decision: arguments, output streams and server options are parameters so
// that tests drive the real entry point without spawning a process.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, opts server.Options) int {
	fs := flag.NewFlagSet("bosun", flag.ContinueOnError)
	// Decision: silence the flag package and print errors and usage ourselves,
	// because help goes to stdout but errors go to stderr (CLI-002, CLI-003).
	fs.SetOutput(io.Discard)
	showVersion := fs.Bool("version", false, "print the version and exit")
	configPath := fs.String("config", "", "path to the YAML configuration `file`")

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
	// Spec: CLI-002
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		usage(stderr)
		return 2
	}

	if *showVersion {
		// Spec: CLI-001
		_, _ = fmt.Fprintln(stdout, version)
		return 0
	}

	// Spec: CLI-002
	if *configPath == "" {
		_, _ = fmt.Fprintln(stderr, "missing --config")
		usage(stderr)
		return 2
	}

	// Spec: CLI-004, CLI-005
	cfg, err := config.Load(*configPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "bosun: %v\n", err)
		return 1
	}
	// Spec: LOG-001
	opts.Version = version
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewJSONHandler(stdout, nil))
	}
	if err := server.Run(ctx, cfg, opts); err != nil {
		// Spec: CLI-005 — Bosun refuses to start.
		_, _ = fmt.Fprintf(stderr, "bosun: %v\n", err)
		return 1
	}
	return 0
}
