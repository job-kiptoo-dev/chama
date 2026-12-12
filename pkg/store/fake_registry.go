package store

import (
	"context"
	"sort"
	"time"

	"chama/pkg/members"
	"chama/pkg/payments"
)

// GetChama implements Registry.
func (f *Fake) GetChama(ctx context.Context) (members.Chama, error) {
	if err := ctx.Err(); err != nil {
		return members.Chama{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return members.Chama{}, f.RegistryErr
	}
	if f.chama == nil {
		return members.Chama{}, ErrChamaNotFound
	}
	return copyChama(*f.chama), nil
}

// UpsertChama implements Registry.
func (f *Fake) UpsertChama(ctx context.Context, name string, contribution *int64, shortCode string) (members.Chama, bool, error) {
	if err := ctx.Err(); err != nil {
		return members.Chama{}, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return members.Chama{}, false, f.RegistryErr
	}
	created := f.chama == nil
	if created {
		f.nextChamaID++
		f.chama = &members.Chama{ID: f.nextChamaID, CreatedAt: f.now()}
	}
	f.chama.Name = name
	f.chama.ShortCode = shortCode
	f.chama.ContributionCents = copyInt64(contribution)
	return copyChama(*f.chama), created, nil
}

// ListMembers implements Registry.
func (f *Fake) ListMembers(ctx context.Context, chamaID int64) ([]members.Member, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return nil, f.RegistryErr
	}
	out := make([]members.Member, 0, len(f.members))
	for _, m := range f.members {
		if m.ChamaID == chamaID {
			out = append(out, copyMember(m))
		}
	}
	return out, nil
}

// GetMember implements Registry.
func (f *Fake) GetMember(ctx context.Context, chamaID, id int64) (members.Member, error) {
	if err := ctx.Err(); err != nil {
		return members.Member{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return members.Member{}, f.RegistryErr
	}
	i, ok := f.memberIndex(chamaID, id)
	if !ok {
		return members.Member{}, ErrMemberNotFound
	}
	return copyMember(f.members[i]), nil
}

// CreateMember implements Registry.
func (f *Fake) CreateMember(ctx context.Context, chamaID int64, name, nameKey string) (members.Member, error) {
	if err := ctx.Err(); err != nil {
		return members.Member{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return members.Member{}, f.RegistryErr
	}
	if f.chama == nil || f.chama.ID != chamaID {
		return members.Member{}, ErrChamaNotFound
	}
	f.nextMemberID++
	m := members.Member{ID: f.nextMemberID, ChamaID: chamaID, Name: name, NameKey: nameKey, CreatedAt: f.now()}
	f.members = append(f.members, m)
	return copyMember(m), nil
}

// UpdateMember implements Registry.
func (f *Fake) UpdateMember(ctx context.Context, chamaID, id int64, p members.Patch) (members.Member, error) {
	if err := ctx.Err(); err != nil {
		return members.Member{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return members.Member{}, f.RegistryErr
	}
	i, ok := f.memberIndex(chamaID, id)
	if !ok {
		return members.Member{}, ErrMemberNotFound
	}
	m := &f.members[i]
	if p.Name != nil {
		m.Name = *p.Name
		m.NameKey = p.NameKey
	}
	if p.Archived != nil {
		switch {
		case !*p.Archived:
			m.ArchivedAt = nil
		case m.ArchivedAt == nil:
			at := dbTime(p.At)
			m.ArchivedAt = &at
		}
	}
	return copyMember(*m), nil
}

// SetLink implements Registry.
func (f *Fake) SetLink(ctx context.Context, transID string, memberID *int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return f.RegistryErr
	}
	if _, ok := f.rows[transID]; !ok {
		return ErrPaymentNotFound
	}
	if memberID != nil && !f.memberExists(*memberID) {
		return ErrMemberNotFound
	}
	if f.links == nil {
		f.links = make(map[string]*int64)
	}
	f.links[transID] = copyInt64(memberID)
	return nil
}

// DeleteLink implements Registry.
func (f *Fake) DeleteLink(ctx context.Context, transID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return f.RegistryErr
	}
	delete(f.links, transID)
	return nil
}

// ListLinksRange implements Registry.
func (f *Fake) ListLinksRange(ctx context.Context, from, to time.Time) (map[string]members.Link, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.RegistryErr != nil {
		return nil, f.RegistryErr
	}
	out := make(map[string]members.Link)
	for id, mid := range f.links {
		r, ok := f.rows[id]
		if !ok || r.p.TransTime.Before(from) || !r.p.TransTime.Before(to) {
			continue
		}
		out[id] = members.Link{TransID: id, MemberID: copyInt64(mid)}
	}
	return out, nil
}

// Links returns the TransIDs that have a manual link, sorted.
func (f *Fake) Links() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.links))
	for id := range f.links {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (f *Fake) memberIndex(chamaID, id int64) (int, bool) {
	for i, m := range f.members {
		if m.ID == id && m.ChamaID == chamaID {
			return i, true
		}
	}
	return 0, false
}

func (f *Fake) memberExists(id int64) bool {
	for _, m := range f.members {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (f *Fake) now() time.Time {
	if f.Now != nil {
		return dbTime(f.Now())
	}
	return dbTime(time.Now())
}

// dbTime mirrors a timestamptz round trip: microsecond precision, in EAT.
func dbTime(t time.Time) time.Time {
	return t.Truncate(time.Microsecond).In(payments.EAT)
}

func copyInt64(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func copyChama(c members.Chama) members.Chama {
	c.ContributionCents = copyInt64(c.ContributionCents)
	return c
}

func copyMember(m members.Member) members.Member {
	if m.ArchivedAt != nil {
		at := *m.ArchivedAt
		m.ArchivedAt = &at
	}
	return m
}
