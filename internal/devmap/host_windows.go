package devmap

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// lock opens a file as nobody else may until it is closed: a directory can't be locked.
func lock(dir string) (io.Closer, error) {
	path := filepath.Join(dir, ".lock")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, errLocked
	}
	if err != nil {
		return nil, &os.PathError{Op: "lock", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

const (
	replaceTries = 20
	replaceAgain = 50 * time.Millisecond
)

// replace waits a little for whoever has the file open, such as a virus scanner: until they
// close it Windows doesn't let it go.
func replace(from, to string) (err error) {
	for range replaceTries {
		err = os.Rename(from, to)
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return err
		}
		time.Sleep(replaceAgain)
	}
	return err
}

// syncDir: Windows can't sync a directory, and doesn't need to.
func syncDir(string) error { return nil }

const (
	system         = "S-1-5-18"
	administrators = "S-1-5-32-544"
	// creatorOwner and ownerRights stand for whoever owns the file.
	creatorOwner = "S-1-3-0"
	ownerRights  = "S-1-3-4"
)

func me() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// MakePrivate leaves the folder, and what gets its rights from it, to this user, SYSTEM and
// the administrators. Then it looks: not every drive has rights.
func MakePrivate(dir string) error {
	user, err := me()
	if err != nil {
		return err
	}
	if checkPrivate(dir) == nil {
		return nil
	}
	if _, _, err := rightsOf(dir); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	err = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	if err := errors.Join(err, checkPrivate(dir)); err != nil {
		return fmt.Errorf("others can read what is in %s, and that can't be changed: take a folder in your own (%w)", dir, err)
	}
	return nil
}

func checkPrivateDir(dir string) error { return checkPrivate(dir) }

// checkPrivate refuses what somebody else owns, or has any right to but SYSTEM and the
// administrators.
func checkPrivate(path string) error {
	sd, trusted, err := rightsOf(path)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil { // without one everybody may do anything
		return fmt.Errorf("%s: everybody can read a private key there", path)
	}
	for i := range uint32(acl.AceCount) {
		var e *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &e); err != nil {
			return err
		}
		if e.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		// a kind of entry that isn't known here may let anybody in
		if e.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("%s: its rights can't be read", path)
		}
		if sid := (*windows.SID)(unsafe.Pointer(&e.SidStart)).String(); !slices.Contains(trusted, sid) {
			return fmt.Errorf("%s: %s can read a private key there; take that right away under Properties, Security", path, sid)
		}
	}
	return nil
}

// rightsOf refuses what somebody else owns: they may change the rights at any time.
func rightsOf(path string) (sd *windows.SECURITY_DESCRIPTOR, trusted []string, err error) {
	user, err := me()
	if err != nil {
		return nil, nil, err
	}
	sd, err = windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, nil, &os.PathError{Op: "read the rights of", Path: path, Err: err}
	}
	trusted = []string{user, system, administrators, creatorOwner, ownerRights}
	owner, _, err := sd.Owner()
	if err != nil {
		return nil, nil, err
	}
	if !slices.Contains(trusted, owner.String()) {
		return nil, nil, fmt.Errorf("%s: it is %s's, who can read a private key there", path, owner)
	}
	return sd, trusted, nil
}
