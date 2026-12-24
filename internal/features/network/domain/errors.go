package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

// Refusal is an edit that can't be done, with the reason the owner reads.
type Refusal struct {
	ddd.DomainError
	Reason string
}

func (e *Refusal) Error() string                   { return "refused" }
func (e *Refusal) ErrorDetails() map[string]string { return map[string]string{"reason": e.Reason} }

func refuse(reason string) error { return &Refusal{Reason: reason} }

// Refuse is for what only an adapter can tell.
func Refuse(reason string) error { return refuse(reason) }

// NotFoundError is about something another tab, or an undo, took away.
type NotFoundError struct{ ddd.DomainError }

func (e *NotFoundError) Error() string { return "not_found" }
