// Package members holds the chama and member model and the pure rules that
// match stored payments to members by payer name and build the per-member
// ledger. Matching happens at read time, never in the callback, so changing
// the member list re-matches every payment. It has no I/O.
package members

import "time"

// Chama is the single chama (one till) the server serves.
type Chama struct {
	ID        int64
	Name      string
	ShortCode string
	// ContributionCents is the expected monthly contribution per member;
	// nil when not set.
	ContributionCents *int64
	CreatedAt         time.Time
}

// Member is one registered chama member. Members are archived, never
// deleted, so old payments keep their owner.
type Member struct {
	ID      int64
	ChamaID int64
	Name    string
	// NameKey is MatchKey(Name), stored for duplicate checks.
	NameKey    string
	ArchivedAt *time.Time
	CreatedAt  time.Time
}

// Link is a manual assignment of a payment. A nil MemberID marks the
// payment as not a member contribution (excluded).
type Link struct {
	TransID  string
	MemberID *int64
}

// Patch is a partial member update. Name, when set, must already be
// normalized and NameKey must be its MatchKey. Archived true archives at At
// unless already archived (the original time is kept); false unarchives.
type Patch struct {
	Name     *string
	NameKey  string
	Archived *bool
	At       time.Time
}
