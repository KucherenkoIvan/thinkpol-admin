package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

// Refusal is about what was asked, with the reason that the admin reads.
type Refusal struct {
	ddd.DomainError
	Code, Reason string
}

func (e *Refusal) Error() string                   { return e.Code }
func (e *Refusal) ErrorDetails() map[string]string { return map[string]string{"reason": e.Reason} }

func refuse(reason string) error { return &Refusal{Code: "refused", Reason: reason} }

func specChanged() error {
	return &Refusal{Code: "spec_changed", Reason: "spec.yaml was changed, look again"}
}

func publishFirst(server string) error {
	return &Refusal{Code: "not_published", Reason: "publish " + server + " first"}
}

// KeyTaken is about a key file that a node would need for its own.
func KeyTaken(file string) error {
	return &Refusal{Code: "key_taken", Reason: file + " is another machine's"}
}

// Refuse is for what the map's builder has against what was asked.
func Refuse(reason string) error { return refuse(reason) }

// Failure is what went wrong while doing what was asked: a disk, thinkpol.
type Failure struct {
	ddd.DomainError
	Reason string
	Cause  error
}

func (e *Failure) Error() string                   { return "failed" }
func (e *Failure) ErrorDetails() map[string]string { return map[string]string{"reason": e.Reason} }
func (e *Failure) Unwrap() error                   { return e.Cause }

// NotFoundError is about something another tab, or an undo, took away.
type NotFoundError struct{ ddd.DomainError }

func (e *NotFoundError) Error() string { return "not_found" }
