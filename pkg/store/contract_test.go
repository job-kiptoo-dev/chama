package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"chama/pkg/payments"
)

// contractIDPrefix marks rows created by the contract tests so the
// integration test can clean them up without touching other data.
const contractIDPrefix = "ZZTEST"

// contractBase is far in the past so contract rows never overlap real data.
var contractBase = time.Date(2001, 1, 10, 9, 0, 0, 0, payments.EAT)

func contractPayment(suffix string, at time.Time, cents int64) payments.Payment {
	name, key := payments.NormalizeName("test", "", suffix)
	return payments.Payment{
		TransID:         contractIDPrefix + suffix,
		TransactionType: "Buy Goods",
		AmountCents:     cents,
		TransTime:       at,
		ShortCode:       "600000",
		FirstName:       "test",
		LastName:        suffix,
		PayerName:       name,
		PayerKey:        key,
		MSISDN:          "2547 ***** 000",
	}
}

// runStoreContract checks the semantics every Store must share. newStore
// must return a store with no rows whose TransID has contractIDPrefix.
func runStoreContract(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	raw := []byte(`{"TransID":"x"}`)

	a := contractPayment("AAAA", contractBase, 1000)
	b := contractPayment("BBBB", contractBase, 2000) // same time as a; higher ID first
	c := contractPayment("CCCC", contractBase.Add(time.Hour), 500)
	outside := contractPayment("DDDD", contractBase.AddDate(0, 0, 5), 700)

	for _, p := range []payments.Payment{a, b, c, outside} {
		ins, err := s.InsertIfAbsent(ctx, p, raw)
		if err != nil {
			t.Fatalf("insert %s: %v", p.TransID, err)
		}
		if !ins {
			t.Fatalf("insert %s: inserted=false on first insert", p.TransID)
		}
	}

	dup := a
	dup.AmountCents = 9999
	ins, err := s.InsertIfAbsent(ctx, dup, raw)
	if err != nil {
		t.Fatalf("duplicate insert: %v", err)
	}
	if ins {
		t.Fatal("duplicate insert reported inserted=true")
	}

	from := contractBase.Add(-time.Hour)
	to := contractBase.AddDate(0, 0, 1)
	got, err := s.ListRange(ctx, from, to, 10)
	if err != nil {
		t.Fatalf("ListRange: %v", err)
	}
	wantIDs := []string{c.TransID, b.TransID, a.TransID}
	if len(got) != len(wantIDs) {
		t.Fatalf("ListRange returned %d rows, want %d: %+v", len(got), len(wantIDs), got)
	}
	for i, id := range wantIDs {
		if got[i].TransID != id {
			t.Errorf("row %d = %s, want %s", i, got[i].TransID, id)
		}
	}
	if got[2].AmountCents != 1000 {
		t.Errorf("duplicate insert overwrote amount: %d", got[2].AmountCents)
	}
	if got[0].PayerName != c.PayerName || got[0].PayerKey != c.PayerKey || got[0].MSISDN != c.MSISDN {
		t.Errorf("round-trip mismatch: %+v", got[0])
	}
	if !got[0].TransTime.Equal(c.TransTime) {
		t.Errorf("TransTime = %v, want %v", got[0].TransTime, c.TransTime)
	}
	if _, off := got[0].TransTime.Zone(); off != 3*3600 {
		t.Errorf("TransTime not in EAT: %v", got[0].TransTime)
	}

	// Half-open: a row exactly at `to` is excluded, exactly at `from` included.
	edge, err := s.ListRange(ctx, contractBase, contractBase.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("ListRange edge: %v", err)
	}
	if len(edge) != 2 || edge[0].TransID != b.TransID || edge[1].TransID != a.TransID {
		t.Errorf("half-open range wrong: %+v", edge)
	}

	limited, err := s.ListRange(ctx, from, to, 2)
	if err != nil {
		t.Fatalf("ListRange limited: %v", err)
	}
	if len(limited) != 2 || limited[0].TransID != c.TransID {
		t.Errorf("limit not applied in order: %+v", limited)
	}

	if _, err := s.ListRange(ctx, from, to, 0); !errors.Is(err, ErrInvalidLimit) {
		t.Errorf("limit 0 err = %v, want ErrInvalidLimit", err)
	}
}
