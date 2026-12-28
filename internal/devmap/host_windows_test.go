package devmap

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
)

// rights gives a file or folder a DACL written as SDDL.
func rights(t *testing.T, path, sddl string) {
	t.Helper()
	if windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil {
		t.Skip("Wine keeps Unix modes and no rights")
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAKeyThatAnotherUserCanReadIsRefused(t *testing.T) {
	user, err := me()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := MakePrivate(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := GenerateSpace(dir, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := keyfile.GenerateNodes(dir, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	space, node := filepath.Join(dir, SpaceKeyFile), filepath.Join(dir, "a.key")
	read := func() [2]bool {
		_, one := ReadSpaceKeys(space)
		_, two := ReadNodeKey(node)
		return [2]bool{one == nil, two == nil}
	}
	if read() != [2]bool{true, true} {
		t.Fatal("keys made in a private folder can't be read")
	}
	const mine = "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;"
	for name, more := range map[string]string{
		"users read": "(A;;FR;;;BU)", "everybody reads": "(A;;FR;;;WD)", "everybody writes": "(A;;FW;;;WD)", "another user reads": "(A;;FR;;;S-1-5-21-1-2-3-1001)",
	} {
		for _, path := range []string{space, node} {
			rights(t, path, mine+user+")"+more)
		}
		if read() != [2]bool{} {
			t.Errorf("%s, and the keys are taken: %v", name, read())
		}
	}
	for _, path := range []string{space, node} {
		rights(t, path, mine+user+")")
	}
	if read() != [2]bool{true, true} {
		t.Error("keys that are private again are refused")
	}
}

// What is made in the folder later is as private as the folder.
func TestAFolderIsMadePrivate(t *testing.T) {
	dir := t.TempDir()
	rights(t, dir, "D:P(A;OICI;FA;;;WD)")
	if checkPrivate(dir) == nil {
		t.Fatal("a folder that is everybody's is private")
	}
	if err := MakePrivate(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, file} {
		if err := checkPrivate(path); err != nil {
			t.Error(err)
		}
	}
}

// Other things there would get the rights too.
func TestKeysChangeNoRightsOfAFolderInUse(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "photo"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rights(t, dir, "D:P(A;OICI;FA;;;WD)")
	if _, err := GenerateSpace(dir, dir); err == nil {
		t.Error("made keys that everybody can read")
	}
	if checkPrivate(dir) == nil {
		t.Error("the folder's rights changed")
	}
	if _, err := GenerateSpace(filepath.Join(dir, "keys"), t.TempDir()); err != nil {
		t.Errorf("a folder of its own there: %v", err)
	}
}

func TestAFileThatIsOpenIsReplacedOnceItIsClosed(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "new"), filepath.Join(dir, "old")
	for path, text := range map[string]string{from: "new", to: "old"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	open, err := os.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(2*replaceAgain, func() { _ = open.Close() })
	if err := replace(from, to); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(to); string(text) != "new" {
		t.Errorf("it says %q", text)
	}
}
