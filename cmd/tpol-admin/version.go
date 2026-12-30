package main

import (
	"flag"
	"fmt"
	"io"
	"runtime"
)

// version is set by `make build` (-ldflags "-X main.version=...").
var version = "dev"

func runVersion(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	if err := parseArgs(fs, args, 0); err != nil {
		return err
	}
	_, err := fmt.Fprintf(stdout, "tpol-admin %s %s %s/%s\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return err
}
