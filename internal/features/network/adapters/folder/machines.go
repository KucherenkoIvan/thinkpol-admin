package folder

import (
	"encoding/hex"
	"os"
	"path/filepath"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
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
	r, err := f.read()
	if err != nil {
		return f.outcome(err)
	}
	if there, err := f.nameFree(r, name, pub); there || err != nil {
		return err
	}
	return f.outcome(devmap.ReplaceNodePublic(f.links.KeysDir, name, pub))
}
