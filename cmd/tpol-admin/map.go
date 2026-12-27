package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/lists"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
)

func runSpaceKeygen(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	dir := fs.String("out", "keys", "key directory to write space.key and space.pub into")
	recoveryDir := fs.String("recovery-out", "", "directory for recovery.key, e.g. removable media to keep offline (default: -out)")
	if err := parseArgs(fs, args, 0); err != nil {
		return err
	}
	if *recoveryDir == "" {
		*recoveryDir = *dir
	}
	k, err := devmap.GenerateSpace(*dir, *recoveryDir)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "space %v, IPv4 %v, IPv6 %v\n  %s  signing key (private)\n  %s  public keys, for every node\n  %s  recovery key (private): move it offline, nothing here needs it\n",
		k.ID, devmap.IPv4Network(k.ID), k.IPv6Network, filepath.Join(*dir, devmap.SpaceKeyFile), filepath.Join(*dir, devmap.TrustFile), filepath.Join(*recoveryDir, devmap.RecoveryKeyFile))
	return err
}

func runMapBuild(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	var o devmap.BuildOptions
	fs.StringVar(&o.Out, "out", "map.bin", "file to write the signed map to")
	fs.Uint64Var(&o.Version, "version", 0, "map version (default: the current Unix time, or one past the map in -out if that is higher)")
	fs.BoolVar(&o.AllowCutOff, "force", false, "build the map even if it cuts nodes off from the network: they need it by hand")
	_, err := buildMap(fs, &o, args, stdout)
	return err
}

func runMapRotate(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	o := devmap.BuildOptions{Rotate: true}
	fs.StringVar(&o.Out, "out", "map.bin", "file to rotate: the deployed map is read from it and the next one written to it")
	fs.BoolVar(&o.Force, "force", false, "rotate even while the secrets before the last change still work: nodes that have no newer map are cut off until they get this one")
	spec, err := buildMap(fs, &o, args, stdout)
	if err != nil {
		return err
	}
	names := make([]string, len(spec.Nodes))
	for i, n := range spec.Nodes {
		names[i] = n.Name
	}
	_, err = fmt.Fprintf(stdout,
		"rotate: copy %s to every node's map file; every node takes the same file, within its map poll or on SIGHUP: %s\n",
		o.Out, strings.Join(names, ", "))
	return err
}

// buildMap is what map build and map rotate share.
func buildMap(fs *flag.FlagSet, o *devmap.BuildOptions, args []string, stdout io.Writer) (*devmap.Spec, error) {
	fs.StringVar(&o.KeysDir, "keys", "keys", "key directory: space.key, space.pub and <name>.pub for every node; the maps' link secrets are kept there too")
	if err := parseArgs(fs, args, 1); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return nil, err
	}
	spec, err := devmap.ParseSpec(fs.Arg(0), data, os.LookupEnv)
	if err != nil {
		return nil, err
	}
	if err := devmap.ReadLists(spec, os.ReadFile); err != nil {
		return nil, err
	}
	keys, err := devmap.LoadKeys(o.KeysDir, spec)
	if err != nil {
		return nil, err
	}
	o.Now = time.Now()
	b, err := devmap.BuildFile(spec, keys, *o)
	if err != nil {
		return nil, err
	}
	msg := fmt.Sprintf("map version %d of space %v: %d nodes, %d bytes, written to %s\n", b.Version, keys.Space, len(spec.Nodes), b.Size, o.Out)
	if b.NothingKept {
		msg += fmt.Sprintf("every link secret is new, and those of the map before were not kept (%s is new): nodes on that map can't connect to nodes on this one, so copy it to every node by hand\n", filepath.Join(o.KeysDir, devmap.SecretsFile))
	}
	if !b.PreviousUntil.IsZero() {
		msg += fmt.Sprintf("every link secret is new; the ones before work until %s: every node needs this map or a later one by then\n", devmap.Date(b.PreviousUntil))
	}
	if len(b.Removed) > 0 {
		msg += "taken out: " + strings.Join(b.Removed, ", ") + "\n"
	}
	if len(b.CutOff) > 0 {
		msg += "cut off until they get this map by hand: " + strings.Join(b.CutOff, ", ") + "\n"
	}
	if len(b.Unresolved) > 0 {
		msg += "warning: left out, for they have no address now: " + strings.Join(b.Unresolved, ", ") + "\n"
	}
	_, err = fmt.Fprint(stdout, msg)
	return spec, err
}

func runMapInspect(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	dir := fs.String("keys", "keys", "key directory: the map is verified against its space.pub, and its <name>.pub files name node ids")
	nodeKey := fs.String("node-key", "", "a node's <name>.key: print the section sealed to it")
	if err := parseArgs(fs, args, 1); err != nil {
		return err
	}
	trust, err := devmap.ReadTrust(filepath.Join(*dir, devmap.TrustFile))
	if err != nil {
		return err
	}
	env, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	m, err := netmap.Verify(env, trust)
	if err != nil {
		return fmt.Errorf("%s is not a valid map of space %v: %w", fs.Arg(0), trust.SpaceID, err)
	}
	if _, err := fmt.Fprintf(stdout, "valid map, signed by the space key in %s\n", filepath.Join(*dir, devmap.TrustFile)); err != nil {
		return err
	}
	if err := devmap.DescribeHeader(stdout, m); err != nil {
		return err
	}
	if *nodeKey == "" {
		return nil
	}
	key, err := devmap.ReadNodeKey(*nodeKey)
	if err != nil {
		return err
	}
	section, err := m.Open(key.Map)
	if err != nil {
		return fmt.Errorf("%s: %w", *nodeKey, err)
	}
	names, err := devmap.ReadNames(*dir)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "\nsection for %s\n", *nodeKey); err != nil {
		return err
	}
	return devmap.DescribeSection(stdout, section, names)
}

func runMapSpec(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	if err := parseArgs(fs, args, 0); err != nil {
		return err
	}
	_, err := io.WriteString(stdout, devmap.Reference)
	return err
}

func runListsBuild(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	format := fs.String("format", "", "source format, v2fly or dbip (default: from the file name, *.dat or *.csv, optionally .gz)")
	only := fs.String("only", "", "comma-separated list names to build, e.g. ru,by (default: every list in the source)")
	out := fs.String("out", ".", "directory to write the blobs to")
	if err := parseArgs(fs, args, 1); err != nil {
		return err
	}
	var names []string
	if *only != "" {
		names = strings.Split(strings.ToLower(*only), ",")
	}
	f, built, err := lists.BuildFile(fs.Arg(0), lists.Format(*format), names, *out)
	if err != nil {
		return err
	}
	return devmap.WriteListsReport(stdout, stderr, f, built)
}
