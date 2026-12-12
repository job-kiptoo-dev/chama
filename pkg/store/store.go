// Package store persists payments (Store) and the chama, its members and
// manual payment links (Registry). Both have a Postgres implementation and
// an in-memory Fake with the same semantics for tests.
package store

import (
	"context"
	"errors"
	"time"

	"chama/pkg/payments"
)

// ErrInvalidLimit is returned by ListRange when limit is not positive.
var ErrInvalidLimit = errors.New("store: limit must be positive")

// Store is the payment repository.
type Store interface {
	// InsertIfAbsent stores p with its raw JSON callback body unless a
	// payment with the same TransID already exists. inserted reports whether
	// a new row was written.
	InsertIfAbsent(ctx context.Context, p payments.Payment, raw []byte) (inserted bool, err error)
	// ListRange returns at most limit payments with from <= TransTime < to,
	// ordered by TransTime desc, TransID desc. Times are returned in EAT.
	ListRange(ctx context.Context, from, to time.Time, limit int) ([]payments.Payment, error)
}
