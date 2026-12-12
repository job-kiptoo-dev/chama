package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"chama/pkg/members"
	"chama/pkg/payments"
	"chama/pkg/store"
)

const linkTransID = "RKTQDM9L01"

func linkPath(transID string) string { return "/api/payments/" + transID + "/link" }

// linkEnv has a chama, members Jane Kamau and Peter Otieno, and one
// December payment from JANE KAMAU.
func linkEnv(t *testing.T) (*regEnv, MemberJSON, MemberJSON) {
	t.Helper()
	e := newRegEnv(t, testShortCode)
	e.putChama(t, `{"name":"Chama","monthly_contribution_cents":null}`, http.StatusCreated)
	jane := e.createMember(t, "Jane Kamau")
	peter := e.createMember(t, "Peter Otieno")
	seedPayment(t, e.st, linkTransID, "JANE", "KAMAU", 1000, time.Date(2026, 12, 2, 9, 0, 0, 0, payments.EAT))
	return e, jane, peter
}

func (e *regEnv) paymentMatch(t *testing.T, transID string) PaymentEntryJSON {
	t.Helper()
	h := NewRead(e.st, e.st, testAPIToken, func() time.Time { return fixedNow }, quietLogger())
	rec := getPayments(h, "?month=2026-12", "Bearer "+testAPIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/payments = %d %s", rec.Code, rec.Body.String())
	}
	return paymentEntry(t, decodePayments(t, rec.Body), transID)
}

func TestSetLink(t *testing.T) {
	e, _, peter := linkEnv(t)

	rec := e.do(http.MethodPut, linkPath(linkTransID), fmt.Sprintf(`{"member_id":%d}`, peter.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("link = %d %s", rec.Code, rec.Body.String())
	}
	assertNoStore(t, rec)
	if want := fmt.Sprintf(`{"trans_id":"%s","member_id":%d,"match":"linked"}`, linkTransID, peter.ID); rec.Body.String() != want {
		t.Errorf("body = %s, want %s", rec.Body.String(), want)
	}

	rec = e.do(http.MethodPut, linkPath(linkTransID), `{"member_id":null}`)
	if want := fmt.Sprintf(`{"trans_id":"%s","member_id":null,"match":"excluded"}`, linkTransID); rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Errorf("exclude = %d %s, want %s", rec.Code, rec.Body.String(), want)
	}
}

func TestSetLinkToArchivedMember(t *testing.T) {
	e, jane, _ := linkEnv(t)
	if rec := e.do(http.MethodPatch, fmt.Sprintf("/api/members/%d", jane.ID), `{"archived":true}`); rec.Code != http.StatusOK {
		t.Fatalf("archive = %d", rec.Code)
	}
	rec := e.do(http.MethodPut, linkPath(linkTransID), fmt.Sprintf(`{"member_id":%d}`, jane.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("link to archived = %d %s", rec.Code, rec.Body.String())
	}
	if p := e.paymentMatch(t, linkTransID); p.Match != "linked" || p.MemberName != "Jane Kamau" {
		t.Errorf("payment = %+v", p)
	}
}

func TestSetLinkErrors(t *testing.T) {
	tests := []struct {
		name, transID, body string
		status              int
		code                string
	}{
		{"lowercase trans id", "rktqdm9l01", `{"member_id":null}`, 400, codeInvalidTransID},
		{"short trans id", "ABC", `{"member_id":null}`, 400, codeInvalidTransID},
		{"member_id absent", linkTransID, `{}`, 400, codeInvalidJSON},
		{"malformed", linkTransID, `{"member_id":`, 400, codeInvalidJSON},
		{"unknown field", linkTransID, `{"member_id":null,"x":1}`, 400, codeInvalidJSON},
		{"trailing", linkTransID, `{"member_id":null}{}`, 400, codeInvalidJSON},
		{"zero", linkTransID, `{"member_id":0}`, 400, codeInvalidID},
		{"negative", linkTransID, `{"member_id":-1}`, 400, codeInvalidID},
		{"float", linkTransID, `{"member_id":1.5}`, 400, codeInvalidID},
		{"exponent", linkTransID, `{"member_id":1e2}`, 400, codeInvalidID},
		{"string", linkTransID, `{"member_id":"1"}`, 400, codeInvalidID},
		{"overflow", linkTransID, `{"member_id":99999999999999999999}`, 400, codeInvalidID},
		{"unknown member", linkTransID, `{"member_id":999}`, 422, codeInvalidMember},
		{"unknown payment", "RKTQDM9L99", `{"member_id":1}`, 404, codePaymentNotFound},
		{"unknown payment excluded", "RKTQDM9L99", `{"member_id":null}`, 404, codePaymentNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, _, _ := linkEnv(t)
			assertErrorCode(t, e.do(http.MethodPut, linkPath(tt.transID), tt.body), tt.status, tt.code)
			if len(e.st.Links()) != 0 {
				t.Errorf("rejected request stored a link: %v", e.st.Links())
			}
		})
	}

	t.Run("no chama", func(t *testing.T) {
		e := newRegEnv(t, testShortCode)
		seedPayment(t, e.st, linkTransID, "JANE", "KAMAU", 1000, fixedNow)
		assertErrorCode(t, e.do(http.MethodPut, linkPath(linkTransID), `{"member_id":null}`), http.StatusConflict, codeChamaNotFound)
	})
}

// raceRegistry reports the member as present but SetLink as if it was
// removed in between.
type raceRegistry struct{ *store.Fake }

func (raceRegistry) GetMember(context.Context, int64, int64) (members.Member, error) {
	return members.Member{ID: 1}, nil
}

func (raceRegistry) SetLink(context.Context, string, *int64) error {
	return store.ErrMemberNotFound
}

func TestSetLinkMemberRace(t *testing.T) {
	st := store.NewFake()
	if _, _, err := st.UpsertChama(context.Background(), "Chama", nil, testShortCode); err != nil {
		t.Fatal(err)
	}
	h := NewRegistry(raceRegistry{st}, testAPIToken, testShortCode, nil, quietLogger())
	rec := httptest.NewRecorder()
	registryMux(h).ServeHTTP(rec, authRequest(http.MethodPut, linkPath(linkTransID), `{"member_id":1}`))
	assertErrorCode(t, rec, http.StatusUnprocessableEntity, codeInvalidMember)
}

func authRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testAPIToken)
	return req
}

func TestClearLink(t *testing.T) {
	e, _, peter := linkEnv(t)
	if rec := e.do(http.MethodPut, linkPath(linkTransID), fmt.Sprintf(`{"member_id":%d}`, peter.ID)); rec.Code != http.StatusOK {
		t.Fatalf("link = %d", rec.Code)
	}
	for i := 0; i < 2; i++ { // second delete: link already gone
		rec := e.do(http.MethodDelete, linkPath(linkTransID), "")
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("delete %d = %d %q, want 204 empty", i, rec.Code, rec.Body.String())
		}
		assertNoStore(t, rec)
	}
	if rec := e.do(http.MethodDelete, linkPath("RKTQDM9L99"), ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete unknown payment = %d, want 204", rec.Code)
	}
	assertErrorCode(t, e.do(http.MethodDelete, linkPath("bad"), ""), http.StatusBadRequest, codeInvalidTransID)
	if len(e.st.Links()) != 0 {
		t.Errorf("links = %v", e.st.Links())
	}

	e.st.RegistryErr = errors.New("db down")
	assertErrorCode(t, e.do(http.MethodDelete, linkPath(linkTransID), ""), http.StatusInternalServerError, codeInternal)
}

// TestLinkEndToEnd checks the link API through GET /api/payments.
func TestLinkEndToEnd(t *testing.T) {
	e, jane, peter := linkEnv(t)

	if p := e.paymentMatch(t, linkTransID); p.Match != "auto" || p.MemberID == nil || *p.MemberID != jane.ID {
		t.Fatalf("before = %+v, want auto to jane", p)
	}

	if rec := e.do(http.MethodPut, linkPath(linkTransID), fmt.Sprintf(`{"member_id":%d}`, peter.ID)); rec.Code != http.StatusOK {
		t.Fatalf("link = %d", rec.Code)
	}
	if p := e.paymentMatch(t, linkTransID); p.Match != "linked" || p.MemberID == nil || *p.MemberID != peter.ID || p.MemberName != "Peter Otieno" {
		t.Fatalf("linked = %+v", p)
	}

	// A second member with the payer's name would make auto ambiguous, but
	// the manual link keeps the payment with peter.
	e.createMember(t, "Jane Kamau")
	if p := e.paymentMatch(t, linkTransID); p.Match != "linked" || *p.MemberID != peter.ID {
		t.Fatalf("after duplicate member = %+v", p)
	}

	if rec := e.do(http.MethodPut, linkPath(linkTransID), `{"member_id":null}`); rec.Code != http.StatusOK {
		t.Fatalf("exclude = %d", rec.Code)
	}
	if p := e.paymentMatch(t, linkTransID); p.Match != "excluded" || p.MemberID != nil {
		t.Fatalf("excluded = %+v", p)
	}

	if rec := e.do(http.MethodDelete, linkPath(linkTransID), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	// Back to name matching, now ambiguous between the two Jane Kamau.
	if p := e.paymentMatch(t, linkTransID); p.Match != "ambiguous" {
		t.Fatalf("after delete = %+v, want ambiguous", p)
	}
	var resp MembersResponse
	if err := json.Unmarshal(e.do(http.MethodGet, "/api/members", "").Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Members) != 3 {
		t.Errorf("members = %+v", resp.Members)
	}
}

func TestLinkEndToEndDeleteRestoresAuto(t *testing.T) {
	e, jane, peter := linkEnv(t)
	if rec := e.do(http.MethodPut, linkPath(linkTransID), fmt.Sprintf(`{"member_id":%d}`, peter.ID)); rec.Code != http.StatusOK {
		t.Fatalf("link = %d", rec.Code)
	}
	if rec := e.do(http.MethodDelete, linkPath(linkTransID), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	if p := e.paymentMatch(t, linkTransID); p.Match != "auto" || p.MemberID == nil || *p.MemberID != jane.ID {
		t.Fatalf("after delete = %+v, want auto to jane", p)
	}
}
