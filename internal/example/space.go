// Package example is a space to try the app on and to test it with: a folder with
// five nodes, whose map is built and out, and a stand-in for the thinkpol
// installed on one of them. Nothing outside the folder is touched.
package example

import (
	"os"
	"path/filepath"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
)

const Spec = `# my space
space: {name: example}

nodes:
  - name: laptop   # this machine
  - {name: desktop}
  - {name: nas} # in the attic
  - name: relay-home
    lan: false
    tunnel: false
    endpoints: ["udp://192.0.2.10:443", "reality://192.0.2.10:443"]
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
    ingress: true
    relay: true
    egress: true
  # rented until May
  - name: relay
    lan: false
    tunnel: false
    endpoints:
      - reality://198.51.100.7:443
      - udp://198.51.100.7:443
    reality: {target: 192.0.2.81:443, server_names: [www.example.org]}
    ingress: true
    relay: true
    egress: true

# who reaches whom
paths:
  - [laptop, relay-home]
  - [laptop, relay]
  - [desktop, relay-home]
  - [desktop, relay]
  - [nas, relay-home]
  - [nas, relay]
  - [relay-home, relay]
  - [laptop, relay-home, desktop]
  - [laptop, relay-home, nas]
  - [desktop, relay-home, nas]
  - [laptop, relay, desktop]
  - [laptop, relay, nas]
  - [desktop, relay, nas]

rules:
  - domain-suffix:example.com -> chain:far
  - domain-suffix:example.org -> chain:far
  - default -> chain:home

chains:
  - {name: home, exit_node: relay-home}
  - {name: far, exit_node: relay}
`

// AtHome is a space of this computer, that others join at, and a server that is its exit.
const AtHome = `space: {name: example, stun: ["192.0.2.7:3478"], nostr: ["wss://192.0.2.17"]}
nodes:
  - {name: laptop, ingress: true, exit: relay}
  - name: relay
    lan: false
    tunnel: false
    endpoints: ["udp://192.0.2.10:443"]
    ingress: true
    relay: true
    egress: true
paths:
  - [laptop, relay]
rules:
  - default -> direct
chains:
  - {name: relay, exit_node: relay}
`

// New makes the folder and builds its map.
func New(dir, spec string) error {
	keys := filepath.Join(dir, "keys")
	if err := os.MkdirAll(keys, 0o700); err != nil {
		return err
	}
	if _, err := devmap.GenerateSpace(keys, keys); err != nil {
		return err
	}
	if _, err := keyfile.GenerateNodes(keys, []string{"laptop", "desktop", "nas", "relay-home", "relay"}); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(spec), 0o600); err != nil {
		return err
	}
	return Build(dir)
}

// Build is what the command does, without a word on who is cut off.
func Build(dir string) error {
	file, keys := filepath.Join(dir, "spec.yaml"), filepath.Join(dir, "keys")
	text, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	s, err := devmap.ParseSpec(file, text, os.LookupEnv)
	if err != nil {
		return err
	}
	k, err := devmap.LoadKeys(keys, s)
	if err != nil {
		return err
	}
	_, err = devmap.BuildFile(s, k, devmap.BuildOptions{KeysDir: keys, Out: filepath.Join(dir, "map.bin"), Now: time.Now(), AllowCutOff: true})
	return err
}
