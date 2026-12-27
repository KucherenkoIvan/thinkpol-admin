package edit

import (
	"errors"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// meant is what a port's error means to the admin.
func meant(err error) error {
	var refused *ports.RefusedError
	var taken *ports.KeyTakenError
	var failed *ports.FailedError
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
