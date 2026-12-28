package folder

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// Trust reads the file as the public one that it has to be: one with a private key in
// it is refused.
func (f *Folder) Trust() ([]byte, error) {
	path := filepath.Join(f.links.KeysDir, devmap.TrustFile)
	if _, err := devmap.ReadTrust(path); err != nil {
		return nil, f.outcome(err)
	}
	text, err := os.ReadFile(path)
	return text, f.outcome(err)
}

func (f *Folder) LastMap() (sealed []byte, version uint64, err error) {
	trust, err := devmap.ReadTrust(filepath.Join(f.links.KeysDir, devmap.TrustFile))
	if err == nil {
		sealed, err = os.ReadFile(f.links.Map)
	}
	if err != nil {
		return nil, 0, f.outcome(err)
	}
	m, err := netmap.Verify(sealed, trust)
	if err != nil {
		return nil, 0, f.outcome(err)
	}
	return sealed, m.Header().Version, nil
}

func (f *Folder) SigningKey() (string, error) {
	trust, err := devmap.ReadTrust(filepath.Join(f.links.KeysDir, devmap.TrustFile))
	return hex.EncodeToString(trust.SigningKey), f.outcome(err)
}

func (f *Folder) NodeOf(public []byte) (domain.NodeID, error) {
	pub, err := devmap.ParseNodePublic("its public file", public)
	if err != nil {
		return "", f.outcome(err)
	}
	return domain.NodeID(pub.ID.String()), nil
}

// AddPublic writes the keys and nothing else that came with them.
func (f *Folder) AddPublic(name string, public []byte) error {
	pub, err := devmap.ParseNodePublic("its public file", public)
	if err != nil {
		return f.outcome(err)
	}
	switch there, err := devmap.ReadNodePublic(f.publicFile(name)); {
	case err == nil && there == pub:
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return &ports.KeyTakenError{File: "keys/" + keyfile.NodePublicFile(name)}
	}
	return f.outcome(devmap.WriteNodePublic(f.links.KeysDir, name, pub))
}

// CanRun refuses LAN or tunnel beside a public port too, which only the spec can say.
func (f *Folder) CanRun(switches domain.Switches) error {
	if err := netmap.Switches(switches).CanRun(switches.Ingress); err != nil {
		return &ports.RefusedError{Reason: err.Error()}
	}
	return nil
}
