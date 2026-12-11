-- 0001_create_payments.sql
-- Stores Daraja C2B confirmation callbacks. Idempotent; safe to re-run.
-- RLS is enabled with no policies so the Supabase anon/authenticated roles
-- cannot read or write; the server connects as the database owner.

create table if not exists public.payments (
    trans_id            text        primary key,
    transaction_type    text,
    amount_cents        bigint      not null check (amount_cents > 0),
    trans_time          timestamptz not null,
    business_short_code text        not null,
    bill_ref_number     text,
    first_name          text,
    middle_name         text,
    last_name           text,
    payer_name          text        not null,
    payer_key           text        not null,
    msisdn              text,
    raw                 jsonb       not null,
    received_at         timestamptz not null default now()
);

create index if not exists payments_trans_time_trans_id_idx
    on public.payments (trans_time desc, trans_id desc);

alter table public.payments enable row level security;
