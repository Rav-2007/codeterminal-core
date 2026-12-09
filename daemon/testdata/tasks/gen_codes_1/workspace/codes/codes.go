// Package codes is the shop's error codes, as its API reports them.
package codes

import (
	"errors"
	"fmt"
)

// Code is one error code.
type Code int

// Name is the code's name, as the API reports it.
func (c Code) Name() string { return names[c] }

// Message is the code's message for people.
func (c Code) Message() string { return messages[c] }

// Error is an error carrying a code and a detail.
type Error struct {
	Code   Code
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("%s (%d): %s", e.Code.Name(), int(e.Code), e.Code.Message())
	}
	return fmt.Sprintf("%s (%d): %s: %s", e.Code.Name(), int(e.Code), e.Code.Message(), e.Detail)
}

// New is an error with code c.
func New(c Code, detail string) *Error { return &Error{Code: c, Detail: detail} }

// Is reports whether err carries code c.
func Is(err error, c Code) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == c
}
