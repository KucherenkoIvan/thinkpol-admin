package devmap

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/nacl/box"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// RecoveryRecordFile is in the key directory of a space that was restored: what its
// recovery key signed for the signing key there. Every map needs it.
const RecoveryRecordFile = "recovery-record.bin"

const backupHead = "thinkpol space backup 1\n"

// Backup is what a space's next map is made of elsewhere, as of its last one. The
// signing key isn't in it, nor a private key of a node: no map is built from those.
type Backup struct {
	IPv6Network netip.Prefix `json:"ipv6-network"`
	KeyEpoch    uint64       `json:"key-epoch"`
	Secrets     secretsJSON  `json:"link-secrets"`
	// Files are of the space's folder, by the names they have there.
	Files map[string][]byte `json:"files"`
	// App is what the admin app adds.
	App json.RawMessage `json:"app"`
}

func (b *Backup) String() string   { return "Backup(" + b.Secrets.Space + ", redacted)" }
func (b *Backup) GoString() string { return b.String() }

// ReadBackup returns nil for a space without a map. Links that wait for a machine aren't
// in it: after a restore nobody could join by them.
func ReadBackup(keysDir string) (*Backup, Keys, error) {
	k, err := LoadKeys(keysDir, &Spec{})
	if err != nil {
		return nil, k, err
	}
	s, err := readSecrets(filepath.Join(keysDir, SecretsFile), k.Space, time.Now())
	if errors.Is(err, os.ErrNotExist) || err == nil && s.published == nil {
		return nil, k, nil
	}
	if err != nil {
		return nil, k, err
	}
	b := &Backup{IPv6Network: k.IPv6Network, Files: map[string][]byte{}, Secrets: secretsJSON{
		Space: k.Space.String(), Made: s.made, Secrets: s.kept, Published: s.published, LastMap: s.last,
	}}
	if k.Recovery != nil {
		r, err := netmap.OpenRecovery(k.Recovery, k.RecoveryKey)
		if err != nil {
			return nil, k, err
		}
		b.KeyEpoch = r.KeyEpoch
	}
	return b, k, nil
}

// Of is when the map was made that the backup is of.
func (b *Backup) Of() time.Time { return time.Unix(int64(b.Secrets.Published.Version), 0) } //nolint:gosec // a map's version is a Unix time

// ListFiles are the lists of its spec that are in the space's folder.
func (b *Backup) ListFiles() ([]string, error) {
	s, err := b.Secrets.Published.spec()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, l := range s.Lists {
		if filepath.IsLocal(l.File) {
			files = append(files, l.File)
		}
	}
	return files, nil
}

// Seal makes the file that only the recovery key opens.
func (b *Backup) Seal(recoveryKey ed25519.PublicKey) ([]byte, error) {
	text, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	to, err := sealingKey(recoveryKey)
	if err != nil {
		return nil, err
	}
	return box.SealAnonymous([]byte(backupHead), text, to, rand.Reader)
}

func OpenBackup(file []byte, recoveryKey ed25519.PrivateKey) (*Backup, error) {
	sealed, ok := bytes.CutPrefix(file, []byte(backupHead))
	if !ok {
		return nil, Refuse("this file is no backup")
	}
	public, err := sealingKey(recoveryKey.Public().(ed25519.PublicKey))
	if err != nil {
		return nil, err
	}
	private := sha512.Sum512(recoveryKey.Seed())
	text, ok := box.OpenAnonymous(nil, sealed, public, (*[32]byte)(private[:32]))
	if !ok {
		return nil, Refuse("the key doesn't open this backup")
	}
	var b Backup
	if json.Unmarshal(text, &b) != nil || b.Secrets.Published == nil {
		return nil, Refuse("this tpol-admin can't read the backup")
	}
	return &b, nil
}

// sealingKey is the X25519 form of an Ed25519 key: u = (1+y)/(1-y) (RFC 7748, 4.1).
func sealingKey(key ed25519.PublicKey) (*[32]byte, error) {
	one := big.NewInt(1)
	p := new(big.Int).Sub(new(big.Int).Lsh(one, 255), big.NewInt(19))
	le := slices.Clone(key)
	le[31] &= 0x7f // the sign of x
	slices.Reverse(le)
	y := new(big.Int).SetBytes(le)
	below := new(big.Int).ModInverse(new(big.Int).Mod(new(big.Int).Sub(one, y), p), p)
	if below == nil {
		return nil, errors.New("the recovery key is no key")
	}
	u := new(big.Int).Mul(new(big.Int).Add(one, y), below)
	var out [32]byte
	u.Mod(u, p).FillBytes(out[:])
	slices.Reverse(out[:])
	return &out, nil
}

var recoveryKeyText = regexp.MustCompile(`(?:^|` + keyfile.RecoveryPrivateKey().Prefix + `)([0-9a-f]{64})(?:"?$)`)

// ParseRecoveryKey takes the key's file, or the key alone as it was typed off paper.
func ParseRecoveryKey(text string) (ed25519.PrivateKey, error) {
	found := recoveryKeyText.FindStringSubmatch(strings.ToLower(strings.Join(strings.Fields(text), "")))
	if found == nil {
		return nil, Refuse("a recovery key is %s and 64 digits", keyfile.RecoveryPrivateKey().Prefix)
	}
	seed, err := hex.DecodeString(found[1])
	if err != nil {
		return nil, Refuse("this is no recovery key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// RestoreKeys fills an empty key directory, with another signing key that the recovery
// key vouches for, and returns the spec of the last map. The key epoch is the time, as
// a map's version is: so the next map is newer than any before, however old the backup.
func (b *Backup) RestoreKeys(keysDir string, recoveryKey ed25519.PrivateKey, now time.Time) (spec string, err error) {
	k, err := NewSpaceKeys(nil)
	if err != nil {
		return "", err
	}
	if k.ID, err = netmap.ParseSpaceID(b.Secrets.Space); err != nil {
		return "", err
	}
	k.IPv6Network, k.Recovery = b.IPv6Network, recoveryKey
	record, err := netmap.SignRecovery(recoveryKey, netmap.Recovery{
		SpaceID: k.ID, KeyEpoch: max(b.KeyEpoch+1, uint64(max(now.Unix(), 1))), SigningKey: k.Trust().SigningKey,
	})
	if err != nil {
		return "", err
	}
	if err := WriteNew(filepath.Join(keysDir, RecoveryRecordFile), record); err != nil {
		return "", err
	}
	if err := WriteSpace(keysDir, k); err != nil {
		return "", err
	}
	for name, pub := range b.Secrets.Published.Nodes {
		if err := keyfile.CheckName(name); err != nil {
			return "", err
		}
		if err := WriteNodePublic(keysDir, name, pub); err != nil {
			return "", err
		}
	}
	path := filepath.Join(keysDir, SecretsFile)
	s := NewSecrets(k.ID, b.Secrets.Made, nil)
	s.now, s.used, s.published, s.next = now, b.Secrets.Secrets, b.Secrets.Published, b.Secrets.LastMap
	// Whoever has the computer has the links' secrets too, so the next map replaces them,
	// unless some node may still have only the ones before.
	if s.kept = s.used; s.previousRuns().IsZero() {
		s.made = time.Unix(0, 0)
	}
	file, err := s.stage(path)
	if err != nil {
		return "", err
	}
	defer file.discard()
	if err := file.commit(); err != nil {
		return "", err
	}
	_, err = ReadPublished(keysDir, now)
	return b.Secrets.Published.Spec, err
}

// WriteNew makes the directory too, and fails if the file is there.
func WriteNew(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeNew(path, data)
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Backups is a folder with the backups of one app: those that other apps, of this space
// or another, put there are left alone.
type Backups struct {
	Folder string
	suffix string // from the signing key: a restored app has another
}

const (
	keptBackups  = 10
	backupPrefix = "thinkpol-"
	backupTime   = "20060102-150405"
)

func BackupsOf(folder string, k Keys) Backups {
	return Backups{folder, "-" + hex.EncodeToString(k.Trust().SigningKey[:4]) + ".backup"}
}

// names are the backups', the oldest first.
func (b Backups) names() ([]string, error) {
	files, err := os.ReadDir(b.Folder)
	var names []string
	for _, f := range files {
		at, whole := strings.CutPrefix(f.Name(), backupPrefix)
		at, ours := strings.CutSuffix(at, b.suffix)
		if _, err := time.Parse(backupTime, at); err == nil && ours && whole && f.Type().IsRegular() {
			names = append(names, f.Name())
		}
	}
	return names, err
}

func (b Backups) path(of time.Time) string {
	return filepath.Join(b.Folder, backupPrefix+of.UTC().Format(backupTime)+b.suffix)
}

// Has says whether the backup of the map made then is there. It fails without the folder.
func (b Backups) Has(of time.Time) (bool, error) {
	names, err := b.names()
	return slices.Contains(names, filepath.Base(b.path(of))), err
}

// Add puts a sealed backup beside the ones before, whole or not at all, and drops those
// past the last ten. The folder has to be there: on a drive that isn't, one made in its
// place would be somewhere else.
func (b Backups) Add(of time.Time, sealed []byte) error {
	half := filepath.Join(b.Folder, "."+backupPrefix+"half"+b.suffix)
	_ = os.Remove(half) // of a time before
	err := writeNew(half, sealed)
	if err == nil {
		err = os.Rename(half, b.path(of))
	}
	if err != nil {
		_ = os.Remove(half)
		return err
	}
	names, err := b.names()
	for _, name := range names[:max(0, len(names)-keptBackups)] {
		err = errors.Join(err, os.Remove(filepath.Join(b.Folder, name)))
	}
	return err
}

// Newest is nil if there is none.
func (b Backups) Newest() ([]byte, error) {
	names, err := b.names()
	if err != nil || len(names) == 0 {
		return nil, err
	}
	return os.ReadFile(filepath.Join(b.Folder, names[len(names)-1]))
}

// loadRecovery is nil in a space that was never restored.
func loadRecovery(keysDir string) ([]byte, error) {
	record, err := os.ReadFile(filepath.Join(keysDir, RecoveryRecordFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the recovery record: %w", err)
	}
	return record, nil
}
