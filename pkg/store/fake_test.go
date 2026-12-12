package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"chama/pkg/members"
)

func TestFakeContract(t *testing.T) {
	runStoreContract(t, NewFake())
}

func TestFakeZeroValueUsable(t *testing.T) {
	var f Fake
	ins, err := f.InsertIfAbsent(context.Background(), contractPayment("ZERO", contractBase, 1), []byte(`{}`))
	if err != nil || !ins {
		t.Fatalf("insert into zero-value Fake: ins=%v err=%v", ins, err)
	}
	if f.Len() != 1 {
		t.Fatalf("Len = %d, want 1", f.Len())
	}
}

func TestFakeStoresRawCopy(t *testing.T) {
	f := NewFake()
	raw := []byte(`{"a":1}`)
	p := contractPayment("RAW1", contractBase, 1)
	if _, err := f.InsertIfAbsent(context.Background(), p, raw); err != nil {
		t.Fatal(err)
	}
	raw[0] = 'X'
	got, ok := f.Raw(p.TransID)
	if !ok || string(got) != `{"a":1}` {
		t.Fatalf("Raw = %q, %v", got, ok)
	}
	if _, ok := f.Raw("MISSING1"); ok {
		t.Fatal("Raw found a missing row")
	}
}

func TestFakeInjectedErrors(t *testing.T) {
	boom := errors.New("boom")
	ctx := context.Background()

	f := NewFake()
	f.InsertErr = boom
	if _, err := f.InsertIfAbsent(ctx, contractPayment("ERR1", contractBase, 1), nil); !errors.Is(err, boom) {
		t.Errorf("InsertErr not returned: %v", err)
	}
	f.ListErr = boom
	if _, err := f.ListRange(ctx, contractBase, contractBase.Add(time.Hour), 1); !errors.Is(err, boom) {
		t.Errorf("ListErr not returned: %v", err)
	}
}

func TestFakeCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := NewFake()
	if _, err := f.InsertIfAbsent(ctx, contractPayment("CTX1", contractBase, 1), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("insert err = %v, want context.Canceled", err)
	}
	if _, err := f.ListRange(ctx, contractBase, contractBase.Add(time.Hour), 1); !errors.Is(err, context.Canceled) {
		t.Errorf("list err = %v, want context.Canceled", err)
	}
}

func TestFakeRegistryContract(t *testing.T) {
	runRegistryContract(t, NewFake())
}

func TestFakeRegistryIDsAndNow(t *testing.T) {
	ctx := context.Background()
	fixed := time.Date(2026, 12, 12, 9, 30, 0, 123456789, time.UTC)
	f := NewFake()
	f.Now = func() time.Time { return fixed }
	ch, _, err := f.UpsertChama(ctx, "C", nil, "600000")
	if err != nil {
		t.Fatal(err)
	}
	m, err := f.CreateMember(ctx, ch.ID, "Jane Kamau", "JANE KAMAU")
	if err != nil {
		t.Fatal(err)
	}
	if ch.ID != 1 || m.ID != 1 {
		t.Errorf("ids = %d, %d; want 1, 1", ch.ID, m.ID)
	}
	want := fixed.Truncate(time.Microsecond)
	if !ch.CreatedAt.Equal(want) || !m.CreatedAt.Equal(want) {
		t.Errorf("created_at = %v / %v, want %v", ch.CreatedAt, m.CreatedAt, want)
	}
}

func TestFakeRegistryZeroValueUsable(t *testing.T) {
	var f Fake
	ctx := context.Background()
	if _, err := f.GetChama(ctx); !errors.Is(err, ErrChamaNotFound) {
		t.Fatalf("GetChama = %v", err)
	}
	if _, err := f.InsertIfAbsent(ctx, contractPayment("ZLNK", contractBase, 1), nil); err != nil {
		t.Fatal(err)
	}
	if err := f.SetLink(ctx, contractIDPrefix+"ZLNK", nil); err != nil {
		t.Fatalf("SetLink on zero-value Fake: %v", err)
	}
	if got := f.Links(); len(got) != 1 {
		t.Errorf("Links = %v", got)
	}
}

func TestFakeRegistryCopies(t *testing.T) {
	ctx := context.Background()
	f := NewFake()
	c := int64(100)
	ch, _, err := f.UpsertChama(ctx, "C", &c, "600000")
	if err != nil {
		t.Fatal(err)
	}
	c = 1
	*ch.ContributionCents = 2
	got, err := f.GetChama(ctx)
	if err != nil || *got.ContributionCents != 100 {
		t.Fatalf("Fake aliases contribution: %+v, %v", got, err)
	}
	m, err := f.CreateMember(ctx, ch.ID, "Jane Kamau", "JANE KAMAU")
	if err != nil {
		t.Fatal(err)
	}
	at := contractBase
	a, err := f.UpdateMember(ctx, ch.ID, m.ID, members.Patch{Archived: ptr(true), At: at})
	if err != nil {
		t.Fatal(err)
	}
	*a.ArchivedAt = at.Add(time.Hour)
	again, err := f.GetMember(ctx, ch.ID, m.ID)
	if err != nil || !again.ArchivedAt.Equal(at) {
		t.Fatalf("Fake aliases archived_at: %+v, %v", again, err)
	}
}

func TestFakeRegistryInjectedAndContextErrors(t *testing.T) {
	boom := errors.New("boom")
	f := NewFake()
	f.RegistryErr = boom
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	calls := map[string]func(context.Context) error{
		"GetChama": func(ctx context.Context) error { _, err := f.GetChama(ctx); return err },
		"UpsertChama": func(ctx context.Context) error {
			_, _, err := f.UpsertChama(ctx, "C", nil, "600000")
			return err
		},
		"ListMembers":  func(ctx context.Context) error { _, err := f.ListMembers(ctx, 1); return err },
		"GetMember":    func(ctx context.Context) error { _, err := f.GetMember(ctx, 1, 1); return err },
		"CreateMember": func(ctx context.Context) error { _, err := f.CreateMember(ctx, 1, "A B", "A B"); return err },
		"UpdateMember": func(ctx context.Context) error { _, err := f.UpdateMember(ctx, 1, 1, members.Patch{}); return err },
		"SetLink":      func(ctx context.Context) error { return f.SetLink(ctx, "X", nil) },
		"DeleteLink":   func(ctx context.Context) error { return f.DeleteLink(ctx, "X") },
		"ListLinksRange": func(ctx context.Context) error {
			_, err := f.ListLinksRange(ctx, contractBase, contractBase.Add(time.Hour))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(context.Background()); !errors.Is(err, boom) {
				t.Errorf("RegistryErr not returned: %v", err)
			}
			if err := call(canceled); !errors.Is(err, context.Canceled) {
				t.Errorf("canceled ctx err = %v, want context.Canceled", err)
			}
		})
	}
}
