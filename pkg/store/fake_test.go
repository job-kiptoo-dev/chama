package store

import (
	"context"
	"errors"
	"testing"
	"time"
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
