-- 0002_members.sql
-- Chama setup, member registry and manual payment links. Apply after
-- 0001_create_payments.sql and BEFORE deploying a server that reads these
-- tables (otherwise GET /api/payments returns 500). Idempotent; safe to
-- re-run. RLS is enabled with no policies so the Supabase anon/authenticated
-- roles cannot read or write; the server connects as the database owner.
--
-- Payments are matched to members by name at read time; payment_links only
-- stores manual overrides (member_id null = not a member payment).
--
-- chamas is a singleton (one till, one chama): the singleton column is
-- always true and unique. To support several tills later, drop the
-- chamas_singleton_key and chamas_singleton_true constraints and the
-- singleton column, and scope reads by short_code instead.

create table if not exists public.chamas (
    id                         bigint      generated always as identity primary key,
    name                       text        not null
        constraint chamas_name_len check (char_length(name) between 1 and 80),
    short_code                 text        not null
        constraint chamas_short_code_digits check (short_code ~ '^[0-9]+$')
        constraint chamas_short_code_key unique,
    monthly_contribution_cents bigint      null
        constraint chamas_contribution_range check (
            monthly_contribution_cents is null
            or monthly_contribution_cents between 1 and 10000000000),
    singleton                  boolean     not null default true
        constraint chamas_singleton_true check (singleton)
        constraint chamas_singleton_key unique,
    created_at                 timestamptz not null default now(),
    updated_at                 timestamptz not null default now()
);

create table if not exists public.members (
    id          bigint      generated always as identity primary key,
    chama_id    bigint      not null
        constraint members_chama_id_fkey references public.chamas (id) on delete restrict,
    name        text        not null
        constraint members_name_len check (char_length(name) between 1 and 80),
    name_key    text        not null
        constraint members_name_key_nonempty check (name_key <> ''),
    archived_at timestamptz null,
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now()
);

-- Not unique: two members may share a name (the app confirms duplicates).
create index if not exists members_chama_id_name_key_idx
    on public.members (chama_id, name_key);

create table if not exists public.payment_links (
    trans_id   text        primary key
        constraint payment_links_trans_id_fkey references public.payments (trans_id) on delete cascade,
    -- null = the payment is not a member contribution (excluded).
    member_id  bigint      null
        constraint payment_links_member_id_fkey references public.members (id) on delete restrict,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

create index if not exists payment_links_member_id_idx
    on public.payment_links (member_id);

alter table public.chamas enable row level security;
alter table public.members enable row level security;
alter table public.payment_links enable row level security;
