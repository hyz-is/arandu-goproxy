// Command goproxy builds and checks a folder that works as a Go module proxy.
//
// When a new version of a module is not on GitHub or on proxy.golang.org yet,
// an application cannot build against it without a replace directive in its
// go.mod. This command writes the version into a folder inside the application
// in the layout GOPROXY serves, so a build finds the module through a file://
// proxy instead:
//
//	go run github.com/hyz-is/arandu-goproxy@latest add github.com/hyz-is/arandu-ticket@v0.5.0 \
//	    --from ~/Developer/hyz-is/modules/arandu-ticket --to deploy/goproxy
//
// It prints the two go.sum lines of the version. Once the tag is published,
// verify compares the folder with what proxy.golang.org serves, which is how
// you know the folder can be deleted:
//
//	go run github.com/hyz-is/arandu-goproxy@latest verify github.com/hyz-is/arandu-ticket@v0.5.0 --to deploy/goproxy
//
// Nothing is added to the caller's go.mod: `go run <module>@latest` runs a
// published module without touching the dependency graph.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// version may be stamped by a release build with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage:
  goproxy add <module>@<version> [--from <checkout>] [--to <folder>] [--rev <revision>]
  goproxy verify <module>@<version> [--to <folder>] [--proxy <url>]
  goproxy version

add writes <module>@<version> into the proxy folder from a local Git checkout and
prints its go.sum lines. verify compares the folder with a module proxy.

exit codes of verify: 0 same hashes, 2 different hashes, 3 not on the proxy yet,
1 any other failure.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main with its streams passed in, so tests drive the command without a
// process of their own. It returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 1
	}
	switch args[0] {
	case "add":
		return runAdd(args[1:], stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	case "version", "--version", "-version":
		fmt.Fprintln(stdout, buildVersion())
		return 0
	case "help", "--help", "-h", "-help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "goproxy: unknown command %q\n\n%s", args[0], usage)
		return 1
	}
}

func buildVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

// parseSpecAndFlags reads the path@version argument and the flags in either
// order, which the flag package alone does not: it stops at the first argument
// that is not a flag.
func parseSpecAndFlags(set *flag.FlagSet, args []string) (Spec, error) {
	var positional []string
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		positional, args = []string{args[0]}, args[1:]
	}
	if err := set.Parse(args); err != nil {
		return Spec{}, err
	}
	positional = append(positional, set.Args()...)
	if len(positional) != 1 {
		return Spec{}, fmt.Errorf("expected exactly one <module>@<version> argument, got %d", len(positional))
	}
	return ParseSpec(positional[0])
}

func runAdd(args []string, stdout, stderr io.Writer) int {
	set := flag.NewFlagSet("add", flag.ContinueOnError)
	set.SetOutput(stderr)
	from := set.String("from", ".", "a directory inside the local Git checkout of the module")
	to := set.String("to", "deploy/goproxy", "the proxy folder to write into")
	revision := set.String("rev", "", "the Git revision to publish (default: the tag named after the version)")
	spec, err := parseSpecAndFlags(set, args)
	if err != nil {
		fmt.Fprintln(stderr, "goproxy add:", err)
		return 1
	}

	sums, err := Add(AddOptions{Spec: spec, From: *from, To: *to, Revision: *revision})
	if err != nil {
		fmt.Fprintln(stderr, "goproxy add:", err)
		return 1
	}
	fmt.Fprint(stdout, sums.Lines(spec.Path, spec.Version))
	fmt.Fprintf(stderr, "added %s@%s to %s\n", spec.Path, spec.Version, *to)
	return 0
}

func runVerify(args []string, stdout, stderr io.Writer) int {
	set := flag.NewFlagSet("verify", flag.ContinueOnError)
	set.SetOutput(stderr)
	to := set.String("to", "deploy/goproxy", "the proxy folder to check")
	proxy := set.String("proxy", "https://proxy.golang.org", "the module proxy to compare with")
	spec, err := parseSpecAndFlags(set, args)
	if err != nil {
		fmt.Fprintln(stderr, "goproxy verify:", err)
		return 1
	}

	report, err := Verify(VerifyOptions{Spec: spec, To: *to, Proxy: *proxy})
	if err != nil {
		fmt.Fprintln(stderr, "goproxy verify:", err)
		return 1
	}
	switch report.Verdict {
	case Match:
		fmt.Fprint(stdout, report.Local.Lines(spec.Path, spec.Version))
		fmt.Fprintf(stderr, "same: %s serves %s@%s with the hashes of %s, so the folder can be deleted\n", *proxy, spec.Path, spec.Version, *to)
		return 0
	case Differs:
		fmt.Fprintf(stdout, "folder  %s\nproxy   %s\n", report.Local.Zip, report.Remote.Zip)
		fmt.Fprintf(stdout, "folder  %s (go.mod)\nproxy   %s (go.mod)\n", report.Local.Mod, report.Remote.Mod)
		fmt.Fprintf(stderr, "different: %s serves other content for %s@%s. Keep the folder, and do not rebuild with the published tag until go.sum is settled\n", *proxy, spec.Path, spec.Version)
		return 2
	default:
		fmt.Fprintf(stderr, "not yet: %s does not serve %s@%s. Push the tag, then ask for it once (GOPROXY=%s go list -m %s@%s) and run verify again\n",
			*proxy, spec.Path, spec.Version, *proxy, spec.Path, spec.Version)
		return 3
	}
}
