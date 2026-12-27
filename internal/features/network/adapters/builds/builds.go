// Package builds has the thinkpol binaries that lie beside the app's own (make build).
package builds

import (
	"os"
	"path/filepath"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
)

type Builds struct{}

func (Builds) Thinkpol(arch string) ([]byte, error) {
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		return nil, &ports.FailedError{Reason: err.Error()}
	}
	name := "thinkpol-linux-" + arch
	binary, err := os.ReadFile(filepath.Join(filepath.Dir(self), name))
	if err != nil {
		return nil, &ports.FailedError{Reason: "no " + name + " beside the app"}
	}
	return binary, nil
}
