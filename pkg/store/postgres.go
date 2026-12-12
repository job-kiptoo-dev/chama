package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chama/pkg/payments"
)

// maxConns keeps the long-running server (one process per Vercel instance)
// light on the Supabase pooler.
const maxConns = 2

const insertSQL = `
insert into public.payments (
    trans_id, transaction_type, amount_cents, trans_time, business_short_code,
    bill_ref_number, first_name, middle_name, last_name, payer_name, payer_key,
    msisdn, raw
) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb)
on conflict (trans_id) do nothing`

const listSQL = `
select trans_id, coalesce(transaction_type, ''), amount_cents, trans_time,
       business_short_code, coalesce(bill_ref_number, ''), coalesce(first_name, ''),
       coalesce(middle_name, ''), coalesce(last_name, ''), payer_name, payer_key,
       coalesce(msisdn, '')
from public.payments
where trans_time >= $1 and trans_time < $2
order by trans_time desc, trans_id desc
limit $3`

// Postgres is a Store backed by a pgx pool.
type Postgres struct {
	pool *pgxpool.Pool
}

var _ Store = (*Postgres)(nil)

// NewPostgres connects to databaseURL. It uses the simple query protocol,
// which the Supabase transaction pooler (pgbouncer) requires, and at most two
// connections.
func NewPostgres(ctx context.Context, databaseURL string) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// pgx parse errors can echo the connection string; do not wrap.
		return nil, fmt.Errorf("store: invalid database URL")
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: create pool: %w", err)
	}
	return &Postgres{pool: pool}, nil
}

// Close releases all pool connections.
func (s *Postgres) Close() {
	s.pool.Close()
}

// InsertIfAbsent implements Store.
func (s *Postgres) InsertIfAbsent(ctx context.Context, p payments.Payment, raw []byte) (bool, error) {
	tag, err := s.pool.Exec(ctx, insertSQL,
		p.TransID, p.TransactionType, p.AmountCents, p.TransTime, p.ShortCode,
		p.BillRef, p.FirstName, p.MiddleName, p.LastName, p.PayerName, p.PayerKey,
		p.MSISDN, string(raw),
	)
	if err != nil {
		return false, fmt.Errorf("store: insert payment: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ListRange implements Store.
func (s *Postgres) ListRange(ctx context.Context, from, to time.Time, limit int) ([]payments.Payment, error) {
	if limit <= 0 {
		return nil, ErrInvalidLimit
	}
	rows, err := s.pool.Query(ctx, listSQL, from, to, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list payments: %w", err)
	}
	defer rows.Close()

	out := make([]payments.Payment, 0)
	for rows.Next() {
		var p payments.Payment
		if err := rows.Scan(
			&p.TransID, &p.TransactionType, &p.AmountCents, &p.TransTime, &p.ShortCode,
			&p.BillRef, &p.FirstName, &p.MiddleName, &p.LastName, &p.PayerName, &p.PayerKey,
			&p.MSISDN,
		); err != nil {
			return nil, fmt.Errorf("store: scan payment: %w", err)
		}
		p.TransTime = p.TransTime.In(payments.EAT)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate payments: %w", err)
	}
	return out, nil
}
