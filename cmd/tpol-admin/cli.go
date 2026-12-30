package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
)

type command struct {
	name    string // may be two words
	args    string
	summary string
	run     func(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error
}

func commands() []command {
	return []command{
		{"serve", "[-socket path] [-no-open] [folder]", "open a space's folder on the canvas, in the browser", runServe},
		{"space keygen", "[-out dir] [-recovery-out dir]", "make a space's id, networks, signing and recovery keys", runSpaceKeygen},
		{"map build", "[-keys dir] [-out file] [-version n] [-force] <spec.yaml>", "build and sign a map from a spec (format: map spec)", runMapBuild},
		{"map rotate", "[-keys dir] [-out file] [-force] <spec.yaml>", "rebuild the deployed map with new link secrets and a version past it", runMapRotate},
		{"map send", "[-out file] [-socket path]", "give the built map to the thinkpol on this computer, from where it spreads", runMapSend},
		{"map inspect", "[-keys dir] [-node-key file] <map.bin>", "verify a map and print its header, and a node's section", runMapInspect},
		{"map spec", "", "print the map spec format, annotated", runMapSpec},
		{"link new", "<name> -via <server>", "make a join link for one machine, and print it", runLinkNew},
		{"link list", "", "print the join links, and who asks to join, with which join code", runLinkList},
		{"link approve", "<name> <join code> [-name new] [-lan=false] [-tunnel=false] [-spec file]", "let the machine that shows this join code into the space", runLinkApprove},
		{"link decline", "<name>", "end a join link; the machine that waits is told", runLinkDecline},
		{"lists build", "[-format v2fly|dbip] [-only ru,by] [-out dir] <source>", "build GeoIP list blobs (<out>/<name>.geoip) from a local v2fly geoip.dat or DB-IP Lite CSV; prints the source's attribution", runListsBuild},
		{"version", "", "print the version", runVersion},
	}
}

// errUsage is wrong arguments, with the usage already printed.
var errUsage = errors.New("usage")

// parseArgs takes the flags and exactly n arguments, in any order.
func parseArgs(fs *flag.FlagSet, args []string, n int) error {
	return parseArgsRange(fs, args, n, n)
}

func parseArgsRange(fs *flag.FlagSet, args []string, min, max int) error {
	var rest []string
	for {
		if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
			return err
		} else if err != nil {
			return errUsage
		}
		if fs.NArg() == 0 {
			break
		}
		rest, args = append(rest, fs.Arg(0)), fs.Args()[1:]
	}
	_ = fs.Parse(append([]string{"--"}, rest...)) // so that fs.Args are these
	if len(rest) < min || len(rest) > max {
		fs.Usage()
		return errUsage
	}
	return nil
}

// run returns the exit code: 0, 1 for a failure, 2 for wrong usage.
func run(args []string, stdout, stderr io.Writer) int {
	for _, c := range commands() {
		words := 1
		if len(args) > 1 && c.name == args[0]+" "+args[1] {
			words = 2
		} else if len(args) == 0 || c.name != args[0] {
			continue
		}
		fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
		fs.SetOutput(stderr)
		fs.Usage = func() {
			_, _ = fmt.Fprintf(stderr, "usage: tpol-admin %s %s\n\n%s\n", c.name, c.args, c.summary)
			fs.PrintDefaults()
		}
		switch err := c.run(fs, args[words:], stdout, stderr); {
		case err == nil, errors.Is(err, flag.ErrHelp):
			return 0
		case errors.Is(err, errUsage):
			return 2
		default:
			_, _ = fmt.Fprintf(stderr, "tpol-admin %s: %v\n", c.name, err)
			return 1
		}
	}
	out, code := stderr, 2
	if len(args) > 0 && slices.Contains([]string{"help", "-h", "-help", "--help"}, args[0]) {
		out, code = stdout, 0
	}
	_, _ = fmt.Fprint(out, "usage: tpol-admin <command> [arguments]\n\n")
	for _, c := range commands() {
		_, _ = fmt.Fprintf(out, "  %-13s %s\n", c.name, c.summary)
	}
	return code
}
