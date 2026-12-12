package store

import (
	"context"
	"errors"
	"time"

	"chama/pkg/members"
)

var (
	// ErrChamaNotFound is returned when no chama has been set up, or when a
	// member is created for a chama that does not exist.
	ErrChamaNotFound = errors.New("store: chama not found")
	// ErrMemberNotFound is returned when a member does not exist in the
	// given chama, or a link names a member that does not exist.
	ErrMemberNotFound = errors.New("store: member not found")
	// ErrPaymentNotFound is returned by SetLink for an unknown payment.
	ErrPaymentNotFound = errors.New("store: payment not found")
)

// Registry persists the chama, its members and manual payment links. All
// returned times are in EAT.
type Registry interface {
	// GetChama returns the single chama, or ErrChamaNotFound.
	GetChama(ctx context.Context) (members.Chama, error)
	// UpsertChama creates the chama or updates its name, contribution and
	// short code. created reports whether a new row was written.
	UpsertChama(ctx context.Context, name string, contribution *int64, shortCode string) (ch members.Chama, created bool, err error)
	// ListMembers returns every member of chamaID, archived ones included,
	// ordered by ID.
	ListMembers(ctx context.Context, chamaID int64) ([]members.Member, error)
	// GetMember returns member id of chamaID, or ErrMemberNotFound.
	GetMember(ctx context.Context, chamaID, id int64) (members.Member, error)
	// CreateMember adds an active member. nameKey must be
	// members.MatchKey(name). An unknown chamaID gives ErrChamaNotFound.
	CreateMember(ctx context.Context, chamaID int64, name, nameKey string) (members.Member, error)
	// UpdateMember applies p (see members.Patch) and returns the result, or
	// ErrMemberNotFound.
	UpdateMember(ctx context.Context, chamaID, id int64, p members.Patch) (members.Member, error)
	// SetLink creates or replaces the manual link of transID. A nil
	// memberID marks the payment as excluded. It returns
	// ErrPaymentNotFound or ErrMemberNotFound for unknown references.
	SetLink(ctx context.Context, transID string, memberID *int64) error
	// DeleteLink removes the manual link of transID; a missing link is not
	// an error.
	DeleteLink(ctx context.Context, transID string) error
	// ListLinksRange returns the links of payments with
	// from <= TransTime < to, keyed by TransID.
	ListLinksRange(ctx context.Context, from, to time.Time) (map[string]members.Link, error)
}

// Backend is everything the server persists.
type Backend interface {
	Store
	Registry
}
