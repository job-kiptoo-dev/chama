package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"chama/pkg/members"
	"chama/pkg/payments"
)

// pgForeignKeyViolation is the SQLSTATE of a foreign key violation.
const pgForeignKeyViolation = "23503"

// Foreign key constraint names from migrations/0002_members.sql.
const (
	fkMembersChama      = "members_chama_id_fkey"
	fkPaymentLinksTrans = "payment_links_trans_id_fkey"
	fkPaymentLinksMemb  = "payment_links_member_id_fkey"
)

const getChamaSQL = `
select id, name, short_code, monthly_contribution_cents, created_at
from public.chamas
order by id
limit 1`

// (xmax = 0) is true only for a freshly inserted row.
const upsertChamaSQL = `
insert into public.chamas (name, short_code, monthly_contribution_cents)
values ($1, $2, $3::bigint)
on conflict (singleton) do update set
    name = excluded.name,
    short_code = excluded.short_code,
    monthly_contribution_cents = excluded.monthly_contribution_cents,
    updated_at = now()
returning id, name, short_code, monthly_contribution_cents, created_at, (xmax = 0)`

const memberColumns = `id, chama_id, name, name_key, archived_at, created_at`

const listMembersSQL = `
select ` + memberColumns + `
from public.members
where chama_id = $1
order by id`

const getMemberSQL = `
select ` + memberColumns + `
from public.members
where chama_id = $1 and id = $2`

const createMemberSQL = `
insert into public.members (chama_id, name, name_key)
values ($1, $2, $3)
returning ` + memberColumns

// $3/$4: new name and key, or null to keep. $5: archive (true), unarchive
// (false) or keep (null). Archiving keeps an existing archived_at.
const updateMemberSQL = `
update public.members set
    name = coalesce($3::text, name),
    name_key = case when $3::text is null then name_key else $4::text end,
    archived_at = case
        when $5::boolean is null then archived_at
        when $5::boolean then coalesce(archived_at, $6::timestamptz)
        else null
    end,
    updated_at = now()
where chama_id = $1 and id = $2
returning ` + memberColumns

const setLinkSQL = `
insert into public.payment_links (trans_id, member_id)
values ($1, $2::bigint)
on conflict (trans_id) do update set
    member_id = excluded.member_id,
    updated_at = now()`

const deleteLinkSQL = `delete from public.payment_links where trans_id = $1`

const listLinksRangeSQL = `
select l.trans_id, l.member_id
from public.payment_links l
join public.payments p on p.trans_id = l.trans_id
where p.trans_time >= $1 and p.trans_time < $2`

var _ Backend = (*Postgres)(nil)

// GetChama implements Registry.
func (s *Postgres) GetChama(ctx context.Context) (members.Chama, error) {
	var c members.Chama
	err := s.pool.QueryRow(ctx, getChamaSQL).Scan(&c.ID, &c.Name, &c.ShortCode, &c.ContributionCents, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return members.Chama{}, ErrChamaNotFound
	}
	if err != nil {
		return members.Chama{}, fmt.Errorf("store: get chama: %w", err)
	}
	c.CreatedAt = c.CreatedAt.In(payments.EAT)
	return c, nil
}

// UpsertChama implements Registry.
func (s *Postgres) UpsertChama(ctx context.Context, name string, contribution *int64, shortCode string) (members.Chama, bool, error) {
	var (
		c       members.Chama
		created bool
	)
	err := s.pool.QueryRow(ctx, upsertChamaSQL, name, shortCode, contribution).
		Scan(&c.ID, &c.Name, &c.ShortCode, &c.ContributionCents, &c.CreatedAt, &created)
	if err != nil {
		return members.Chama{}, false, fmt.Errorf("store: upsert chama: %w", err)
	}
	c.CreatedAt = c.CreatedAt.In(payments.EAT)
	return c, created, nil
}

// ListMembers implements Registry.
func (s *Postgres) ListMembers(ctx context.Context, chamaID int64) ([]members.Member, error) {
	rows, err := s.pool.Query(ctx, listMembersSQL, chamaID)
	if err != nil {
		return nil, fmt.Errorf("store: list members: %w", err)
	}
	defer rows.Close()

	out := make([]members.Member, 0)
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan member: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate members: %w", err)
	}
	return out, nil
}

// GetMember implements Registry.
func (s *Postgres) GetMember(ctx context.Context, chamaID, id int64) (members.Member, error) {
	m, err := scanMember(s.pool.QueryRow(ctx, getMemberSQL, chamaID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return members.Member{}, ErrMemberNotFound
	}
	if err != nil {
		return members.Member{}, fmt.Errorf("store: get member: %w", err)
	}
	return m, nil
}

// CreateMember implements Registry.
func (s *Postgres) CreateMember(ctx context.Context, chamaID int64, name, nameKey string) (members.Member, error) {
	m, err := scanMember(s.pool.QueryRow(ctx, createMemberSQL, chamaID, name, nameKey))
	if fkViolation(err, fkMembersChama) {
		return members.Member{}, ErrChamaNotFound
	}
	if err != nil {
		return members.Member{}, fmt.Errorf("store: create member: %w", err)
	}
	return m, nil
}

// UpdateMember implements Registry.
func (s *Postgres) UpdateMember(ctx context.Context, chamaID, id int64, p members.Patch) (members.Member, error) {
	var nameKey *string
	if p.Name != nil {
		k := p.NameKey
		nameKey = &k
	}
	m, err := scanMember(s.pool.QueryRow(ctx, updateMemberSQL, chamaID, id, p.Name, nameKey, p.Archived, p.At))
	if errors.Is(err, pgx.ErrNoRows) {
		return members.Member{}, ErrMemberNotFound
	}
	if err != nil {
		return members.Member{}, fmt.Errorf("store: update member: %w", err)
	}
	return m, nil
}

// SetLink implements Registry.
func (s *Postgres) SetLink(ctx context.Context, transID string, memberID *int64) error {
	_, err := s.pool.Exec(ctx, setLinkSQL, transID, memberID)
	switch {
	case fkViolation(err, fkPaymentLinksTrans):
		return ErrPaymentNotFound
	case fkViolation(err, fkPaymentLinksMemb):
		return ErrMemberNotFound
	case err != nil:
		return fmt.Errorf("store: set link: %w", err)
	}
	return nil
}

// DeleteLink implements Registry.
func (s *Postgres) DeleteLink(ctx context.Context, transID string) error {
	if _, err := s.pool.Exec(ctx, deleteLinkSQL, transID); err != nil {
		return fmt.Errorf("store: delete link: %w", err)
	}
	return nil
}

// ListLinksRange implements Registry.
func (s *Postgres) ListLinksRange(ctx context.Context, from, to time.Time) (map[string]members.Link, error) {
	rows, err := s.pool.Query(ctx, listLinksRangeSQL, from, to)
	if err != nil {
		return nil, fmt.Errorf("store: list links: %w", err)
	}
	defer rows.Close()

	out := make(map[string]members.Link)
	for rows.Next() {
		var l members.Link
		if err := rows.Scan(&l.TransID, &l.MemberID); err != nil {
			return nil, fmt.Errorf("store: scan link: %w", err)
		}
		out[l.TransID] = l
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate links: %w", err)
	}
	return out, nil
}

func scanMember(row pgx.Row) (members.Member, error) {
	var m members.Member
	if err := row.Scan(&m.ID, &m.ChamaID, &m.Name, &m.NameKey, &m.ArchivedAt, &m.CreatedAt); err != nil {
		return members.Member{}, err
	}
	m.CreatedAt = m.CreatedAt.In(payments.EAT)
	if m.ArchivedAt != nil {
		at := m.ArchivedAt.In(payments.EAT)
		m.ArchivedAt = &at
	}
	return m, nil
}

// fkViolation reports whether err is a foreign key violation of constraint.
func fkViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgForeignKeyViolation && pgErr.ConstraintName == constraint
}
