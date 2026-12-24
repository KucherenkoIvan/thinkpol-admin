package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

type MachineNotFoundError struct{ ddd.DomainError }

func (e *MachineNotFoundError) Error() string { return "machine_not_found" }
