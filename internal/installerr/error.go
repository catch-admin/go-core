package installerr

// Error keeps driver and plugin details out of CLI and JSON messages.
type Error struct {
	error
	cause error
}

func WithCause(message, cause error) error {
	return &Error{message, cause}
}

func (e *Error) Unwrap() error        { return e.cause }
func (e *Error) Is(target error) bool { return e.error == target }
