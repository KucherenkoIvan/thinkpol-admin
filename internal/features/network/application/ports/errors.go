package ports

import (
	"errors"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// Meant is what a port's error means to the admin.
func Meant(err error) error {
	var refused *RefusedError
	var taken *KeyTakenError
	var failed *FailedError
	switch {
	case errors.As(err, &refused):
		return domain.Refuse(refused.Reason)
	case errors.As(err, &taken):
		return domain.KeyTaken(taken.File)
	case errors.As(err, &failed):
		return domain.Fail(failed.Reason, err)
	}
	return err
}
