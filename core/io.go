package core

import (
	"errors"
	"io"
)

// ErrTooLarge signals that a complete payload would exceed the caller's budget.
var ErrTooLarge = errors.New("core: payload exceeds size limit")

// ReadAllLimit reads a complete payload. A limit of zero permits only empty input.
// It consumes at most one extra byte to distinguish an exact fit from truncation.
func ReadAllLimit(r io.Reader, limit int64) ([]byte, error) {
	if limit < 0 {
		return nil, errors.New("core: negative read limit")
	}
	lr := &io.LimitedReader{R: r, N: limit}
	data, err := io.ReadAll(lr)
	if err != nil {
		return nil, err
	}
	if lr.N == 0 {
		var probe [1]byte
		if n, err := io.ReadFull(r, probe[:]); n > 0 {
			return nil, ErrTooLarge
		} else if err != io.EOF {
			return nil, err
		}
	}
	return data, nil
}
