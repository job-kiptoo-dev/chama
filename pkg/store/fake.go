package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"chama/pkg/members"
	"chama/pkg/payments"
)

// Fake is an in-memory Backend with the same semantics as Postgres,
// including the foreign keys between payments, members and links. It is
// safe for concurrent use. Set InsertErr, ListErr or RegistryErr (every
// Registry method) to simulate failures, and Now to fix the timestamps it
// records (default time.Now). Set fields before first use.
type Fake struct {
	mu   sync.Mutex
	rows map[string]fakeRow

	chama        *members.Chama
	members      []members.Member // ordered by ID
	links        map[string]*int64
	nextChamaID  int64
	nextMemberID int64

	InsertErr   error
	ListErr     error
	RegistryErr error
	Now         func() time.Time
}

type fakeRow struct {
	p   payments.Payment
	raw []byte
}

var _ Backend = (*Fake)(nil)

// NewFake returns an empty Fake.
func NewFake() *Fake {
	return &Fake{rows: make(map[string]fakeRow)}
}

// InsertIfAbsent implements Store.
func (f *Fake) InsertIfAbsent(ctx context.Context, p payments.Payment, raw []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.InsertErr != nil {
		return false, f.InsertErr
	}
	if f.rows == nil {
		f.rows = make(map[string]fakeRow)
	}
	if _, ok := f.rows[p.TransID]; ok {
		return false, nil
	}
	f.rows[p.TransID] = fakeRow{p: p, raw: append([]byte(nil), raw...)}
	return true, nil
}

// ListRange implements Store.
func (f *Fake) ListRange(ctx context.Context, from, to time.Time, limit int) ([]payments.Payment, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, ErrInvalidLimit
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ListErr != nil {
		return nil, f.ListErr
	}
	out := make([]payments.Payment, 0)
	for _, r := range f.rows {
		if !r.p.TransTime.Before(from) && r.p.TransTime.Before(to) {
			p := r.p
			p.TransTime = p.TransTime.In(payments.EAT)
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].TransTime.Equal(out[j].TransTime) {
			return out[i].TransTime.After(out[j].TransTime)
		}
		return out[i].TransID > out[j].TransID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Len returns the number of stored rows.
func (f *Fake) Len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.rows)
}

// Raw returns a copy of the raw body stored for transID.
func (f *Fake) Raw(transID string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[transID]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), r.raw...), true
}
