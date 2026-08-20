package lang

import "errors"

// Error is a failure whose explanation is worth translating: one the user
// reads and has to act on, rather than one that only ever reaches a log.
//
// Its Error method renders English, so logs and wrapped errors stay in one
// language; the panel and the bot render it through their own catalog with
// [Catalog.ErrorText].
type Error struct {
	Ref Ref
}

// Errorf builds a translatable error.
func Errorf(key string, args ...any) error {
	return &Error{Ref: Msg(key, args...)}
}

// Error renders the message in English.
func (e *Error) Error() string {
	return For(Default).Render(e.Ref)
}

// ErrorText renders an error for the user, translating the ones that carry a
// message of their own and leaving everything else as it came.
func (c *Catalog) ErrorText(err error) string {
	if err == nil {
		return ""
	}
	var translatable *Error
	if errors.As(err, &translatable) {
		return c.Render(translatable.Ref)
	}
	return err.Error()
}
