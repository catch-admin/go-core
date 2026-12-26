// Package access shares an authenticated identity with handlers and resource scopes.
package access

import "context"

type Subject struct {
	ID string
}

func (s Subject) AuthIdentifier() string    { return s.ID }
func (s Subject) AuthPassword() string      { return "" }
func (s Subject) AuthRememberToken() string { return "" }

type subjectKey struct{}

// Current returns the subject set by authentication middleware, or nil for a guest.
func Current(ctx context.Context) *Subject {
	subject, _ := ctx.Value(subjectKey{}).(*Subject)
	return subject
}

// WithSubject makes a middleware's authenticated identity available to handlers and resource scopes.
func WithSubject(ctx context.Context, subject *Subject) context.Context {
	return context.WithValue(ctx, subjectKey{}, subject)
}
