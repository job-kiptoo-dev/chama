package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"chama/pkg/members"
	"chama/pkg/payments"
)

// contractShortCode is the short code of the chama the registry contract
// creates, so the integration test can clean it up.
const contractShortCode = "000999"

func ptr[T any](v T) *T { return &v }

// runRegistryContract checks the semantics every Registry must share. b
// must hold no chama and no rows whose TransID has contractIDPrefix.
func runRegistryContract(t *testing.T, b Backend) {
	t.Helper()
	ctx := context.Background()

	if _, err := b.GetChama(ctx); !errors.Is(err, ErrChamaNotFound) {
		t.Fatalf("GetChama on empty = %v, want ErrChamaNotFound", err)
	}

	// Chama upsert: create, then update in place.
	ch, created, err := b.UpsertChama(ctx, "Test Chama", ptr(int64(200000)), contractShortCode)
	if err != nil || !created {
		t.Fatalf("UpsertChama create: created=%v err=%v", created, err)
	}
	if ch.ID <= 0 || ch.Name != "Test Chama" || ch.ShortCode != contractShortCode ||
		ch.ContributionCents == nil || *ch.ContributionCents != 200000 || ch.CreatedAt.IsZero() {
		t.Fatalf("created chama = %+v", ch)
	}
	assertEAT(t, "chama created_at", ch.CreatedAt)
	ch2, created, err := b.UpsertChama(ctx, "Renamed Chama", nil, contractShortCode)
	if err != nil || created {
		t.Fatalf("UpsertChama update: created=%v err=%v", created, err)
	}
	if ch2.ID != ch.ID || ch2.Name != "Renamed Chama" || ch2.ContributionCents != nil || !ch2.CreatedAt.Equal(ch.CreatedAt) {
		t.Fatalf("updated chama = %+v (was %+v)", ch2, ch)
	}
	got, err := b.GetChama(ctx)
	if err != nil {
		t.Fatalf("GetChama: %v", err)
	}
	if got.ID != ch.ID || got.Name != "Renamed Chama" || got.ContributionCents != nil || got.ShortCode != contractShortCode {
		t.Fatalf("GetChama = %+v", got)
	}

	// Members.
	if _, err := b.CreateMember(ctx, ch.ID+1000, "Nobody Here", "HERE NOBODY"); !errors.Is(err, ErrChamaNotFound) {
		t.Errorf("CreateMember unknown chama = %v, want ErrChamaNotFound", err)
	}
	none, err := b.ListMembers(ctx, ch.ID)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("ListMembers empty = %v, %v; want [] (non-nil)", none, err)
	}
	jane := mustCreate(t, b, ch.ID, "Jane Kamau")
	john := mustCreate(t, b, ch.ID, "John Doe")
	dup := mustCreate(t, b, ch.ID, "Jane Kamau") // duplicates allowed in storage
	if !(jane.ID < john.ID && john.ID < dup.ID) {
		t.Errorf("ids not increasing: %d %d %d", jane.ID, john.ID, dup.ID)
	}
	if jane.ChamaID != ch.ID || jane.NameKey != "JANE KAMAU" || jane.ArchivedAt != nil || jane.CreatedAt.IsZero() {
		t.Errorf("created member = %+v", jane)
	}
	assertEAT(t, "member created_at", jane.CreatedAt)

	gm, err := b.GetMember(ctx, ch.ID, john.ID)
	if err != nil || gm.ID != john.ID || gm.Name != "John Doe" || !gm.CreatedAt.Equal(john.CreatedAt) {
		t.Errorf("GetMember = %+v, %v", gm, err)
	}
	if _, err := b.GetMember(ctx, ch.ID, dup.ID+1000); !errors.Is(err, ErrMemberNotFound) {
		t.Errorf("GetMember missing = %v, want ErrMemberNotFound", err)
	}
	if _, err := b.GetMember(ctx, ch.ID+1000, john.ID); !errors.Is(err, ErrMemberNotFound) {
		t.Errorf("GetMember wrong chama = %v, want ErrMemberNotFound", err)
	}

	// Rename only.
	renamed, err := b.UpdateMember(ctx, ch.ID, dup.ID, members.Patch{Name: ptr("Jane Wanjiru"), NameKey: "JANE WANJIRU"})
	if err != nil || renamed.Name != "Jane Wanjiru" || renamed.NameKey != "JANE WANJIRU" || renamed.ArchivedAt != nil {
		t.Fatalf("rename = %+v, %v", renamed, err)
	}
	// Archive sets At; archiving again keeps the first time.
	t1 := contractBase.Add(24 * time.Hour)
	a1, err := b.UpdateMember(ctx, ch.ID, dup.ID, members.Patch{Archived: ptr(true), At: t1})
	if err != nil || a1.ArchivedAt == nil || !a1.ArchivedAt.Equal(t1) || a1.Name != "Jane Wanjiru" {
		t.Fatalf("archive = %+v, %v", a1, err)
	}
	assertEAT(t, "archived_at", *a1.ArchivedAt)
	a2, err := b.UpdateMember(ctx, ch.ID, dup.ID, members.Patch{Archived: ptr(true), At: t1.Add(time.Hour)})
	if err != nil || a2.ArchivedAt == nil || !a2.ArchivedAt.Equal(t1) {
		t.Fatalf("re-archive = %+v, %v; want archived_at kept at %v", a2, err, t1)
	}
	// Unarchive with a rename in the same patch.
	u, err := b.UpdateMember(ctx, ch.ID, dup.ID, members.Patch{Name: ptr("Jane Akinyi"), NameKey: "AKINYI JANE", Archived: ptr(false), At: t1})
	if err != nil || u.ArchivedAt != nil || u.Name != "Jane Akinyi" || u.NameKey != "AKINYI JANE" {
		t.Fatalf("unarchive+rename = %+v, %v", u, err)
	}
	// Empty patch is a no-op.
	same, err := b.UpdateMember(ctx, ch.ID, dup.ID, members.Patch{})
	if err != nil || same.Name != "Jane Akinyi" || same.ArchivedAt != nil {
		t.Fatalf("empty patch = %+v, %v", same, err)
	}
	if _, err := b.UpdateMember(ctx, ch.ID, dup.ID+1000, members.Patch{Archived: ptr(true), At: t1}); !errors.Is(err, ErrMemberNotFound) {
		t.Errorf("UpdateMember missing = %v, want ErrMemberNotFound", err)
	}
	if _, err := b.UpdateMember(ctx, ch.ID+1000, dup.ID, members.Patch{Archived: ptr(true), At: t1}); !errors.Is(err, ErrMemberNotFound) {
		t.Errorf("UpdateMember wrong chama = %v, want ErrMemberNotFound", err)
	}
	// Archive john for the link checks below.
	if _, err := b.UpdateMember(ctx, ch.ID, john.ID, members.Patch{Archived: ptr(true), At: t1}); err != nil {
		t.Fatalf("archive john: %v", err)
	}

	list, err := b.ListMembers(ctx, ch.ID)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if len(list) != 3 || list[0].ID != jane.ID || list[1].ID != john.ID || list[2].ID != dup.ID {
		t.Fatalf("ListMembers = %+v, want ordered by id incl. archived", list)
	}
	if list[1].ArchivedAt == nil || !list[1].ArchivedAt.Equal(t1) || list[2].Name != "Jane Akinyi" {
		t.Errorf("ListMembers state = %+v", list)
	}
	if other, err := b.ListMembers(ctx, ch.ID+1000); err != nil || len(other) != 0 {
		t.Errorf("ListMembers other chama = %v, %v", other, err)
	}

	// Links.
	raw := []byte(`{}`)
	in1 := contractPayment("LNK1", contractBase, 100)
	in2 := contractPayment("LNK2", contractBase.Add(time.Hour), 200)
	out := contractPayment("LNK3", contractBase.AddDate(0, 0, 3), 300)
	for _, p := range []payments.Payment{in1, in2, out} {
		if _, err := b.InsertIfAbsent(ctx, p, raw); err != nil {
			t.Fatalf("insert %s: %v", p.TransID, err)
		}
	}
	if err := b.SetLink(ctx, contractIDPrefix+"MISSING", ptr(jane.ID)); !errors.Is(err, ErrPaymentNotFound) {
		t.Errorf("SetLink unknown payment = %v, want ErrPaymentNotFound", err)
	}
	if err := b.SetLink(ctx, in1.TransID, ptr(dup.ID+1000)); !errors.Is(err, ErrMemberNotFound) {
		t.Errorf("SetLink unknown member = %v, want ErrMemberNotFound", err)
	}
	if err := b.SetLink(ctx, in1.TransID, ptr(jane.ID)); err != nil {
		t.Fatalf("SetLink: %v", err)
	}
	if err := b.SetLink(ctx, in1.TransID, nil); err != nil { // replace with excluded
		t.Fatalf("SetLink replace: %v", err)
	}
	if err := b.SetLink(ctx, in2.TransID, ptr(john.ID)); err != nil { // archived member allowed
		t.Fatalf("SetLink archived member: %v", err)
	}
	if err := b.SetLink(ctx, out.TransID, ptr(jane.ID)); err != nil {
		t.Fatalf("SetLink out of range: %v", err)
	}

	links, err := b.ListLinksRange(ctx, contractBase, contractBase.Add(time.Hour))
	if err != nil {
		t.Fatalf("ListLinksRange: %v", err)
	}
	if len(links) != 1 {
		t.Fatalf("half-open ListLinksRange = %+v, want only %s", links, in1.TransID)
	}
	if l := links[in1.TransID]; l.TransID != in1.TransID || l.MemberID != nil {
		t.Errorf("link %s = %+v, want excluded", in1.TransID, l)
	}
	links, err = b.ListLinksRange(ctx, contractBase, contractBase.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("ListLinksRange: %v", err)
	}
	if len(links) != 2 || links[in2.TransID].MemberID == nil || *links[in2.TransID].MemberID != john.ID {
		t.Fatalf("ListLinksRange = %+v", links)
	}

	if err := b.DeleteLink(ctx, in1.TransID); err != nil {
		t.Fatalf("DeleteLink: %v", err)
	}
	if err := b.DeleteLink(ctx, in1.TransID); err != nil {
		t.Fatalf("DeleteLink absent: %v", err)
	}
	links, err = b.ListLinksRange(ctx, contractBase, contractBase.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("ListLinksRange: %v", err)
	}
	if _, ok := links[in1.TransID]; ok || len(links) != 1 {
		t.Errorf("after delete = %+v", links)
	}
	empty, err := b.ListLinksRange(ctx, contractBase.AddDate(0, 0, 10), contractBase.AddDate(0, 0, 11))
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("ListLinksRange empty = %v, %v; want {} (non-nil)", empty, err)
	}
}

func mustCreate(t *testing.T, b Backend, chamaID int64, name string) members.Member {
	t.Helper()
	m, err := b.CreateMember(context.Background(), chamaID, name, members.MatchKey(name))
	if err != nil {
		t.Fatalf("CreateMember %s: %v", name, err)
	}
	if m.ID <= 0 || m.Name != name {
		t.Fatalf("CreateMember = %+v", m)
	}
	return m
}

func assertEAT(t *testing.T, what string, at time.Time) {
	t.Helper()
	if _, off := at.Zone(); off != 3*3600 {
		t.Errorf("%s not in EAT: %v", what, at)
	}
}
