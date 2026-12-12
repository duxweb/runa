package queue

import "errors"

// ErrUnsupported reports a driver operation that is intentionally unavailable.
var ErrUnsupported = errors.New("queue operation is unsupported")

// ErrStaleReservation reports a job that has been claimed by another worker.
var ErrStaleReservation = errors.New("queue reservation is no longer current")
