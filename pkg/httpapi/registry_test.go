package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chama/pkg/members"
	"chama/pkg/store"
)

const testShortCode = "600000"

type regEnv struct {
	h    *Registry
	st   *store.Fake
	logs *bytes.Buffer
	now  *time.Time
	mux  *http.ServeMux
}

func newRegEnv(t *testing.T, shortCode string) *regEnv {
	t.Helper()
	now := fixedNow
	e := &regEnv{st: store.NewFake(), logs: &bytes.Buffer{}, now: &now}
	e.st.Now = func() time.Time { return *e.now }
	logger := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.h = NewRegistry(e.st, testAPIToken, shortCode, func() time.Time { return *e.now }, logger)
	e.mux = registryMux(e.h)
	return e
}

// registryMux mirrors the pkg/server routes so path values are set.
func registryMux(h *Registry) *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/chama", h.Chama)
	m.HandleFunc("PUT /api/chama", h.PutChama)
	m.HandleFunc("GET /api/members", h.Members)
	m.HandleFunc("POST /api/members", h.CreateMember)
	m.HandleFunc("PATCH /api/members/{id}", h.UpdateMember)
	m.HandleFunc("PUT /api/payments/{trans_id}/link", h.SetLink)
	m.HandleFunc("DELETE /api/payments/{trans_id}/link", h.ClearLink)
	return m
}

func (e *regEnv) do(method, target, body string) *httptest.ResponseRecorder {
	return e.doAuth(method, target, body, "Bearer "+testAPIToken)
}

func (e *regEnv) doAuth(method, target, body, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *regEnv) putChama(t *testing.T, body string, wantStatus int) ChamaJSON {
	t.Helper()
	rec := e.do(http.MethodPut, "/api/chama", body)
	if rec.Code != wantStatus {
		t.Fatalf("PUT /api/chama = %d %s, want %d", rec.Code, rec.Body.String(), wantStatus)
	}
	var c ChamaJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatalf("decode chama: %v", err)
	}
	return c
}

func (e *regEnv) createMember(t *testing.T, name string) MemberJSON {
	t.Helper()
	body, err := json.Marshal(map[string]any{"name": name, "allow_duplicate_name": true})
	if err != nil {
		t.Fatal(err)
	}
	rec := e.do(http.MethodPost, "/api/members", string(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/members = %d %s", rec.Code, rec.Body.String())
	}
	var m MemberJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode member: %v", err)
	}
	return m
}

func assertErrorCode(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d (body %s), want %d", rec.Code, rec.Body.String(), wantStatus)
	}
	var e errorBody
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil || e.Code != wantCode || e.Error == "" {
		t.Fatalf("body %s, want error object with code %q", rec.Body.String(), wantCode)
	}
	assertNoStore(t, rec)
}

func assertNoStore(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

func assertGolden(t *testing.T, name string, body []byte) {
	t.Helper()
	var got bytes.Buffer
	if err := json.Indent(&got, body, "", "  "); err != nil {
		t.Fatalf("indent: %v", err)
	}
	got.WriteByte('\n')
	golden := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(golden, got.Bytes(), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Errorf("%s mismatch\n got: %s\nwant: %s", name, got.String(), want)
	}
}

type route struct{ method, target, body string }

var registryRoutes = []route{
	{http.MethodGet, "/api/chama", ""},
	{http.MethodPut, "/api/chama", `{"name":"Chama","monthly_contribution_cents":null}`},
	{http.MethodGet, "/api/members", ""},
	{http.MethodPost, "/api/members", `{"name":"Jane Kamau"}`},
	{http.MethodPatch, "/api/members/1", `{"archived":true}`},
	{http.MethodPut, "/api/payments/RKTQDM7W6S/link", `{"member_id":null}`},
	{http.MethodDelete, "/api/payments/RKTQDM7W6S/link", ""},
}

func TestRegistryAuth(t *testing.T) {
	for _, rt := range registryRoutes {
		for _, auth := range []string{"", "Bearer wrong-token", "Basic " + testAPIToken} {
			t.Run(rt.method+" "+rt.target+" "+auth, func(t *testing.T) {
				e := newRegEnv(t, testShortCode)
				rec := e.doAuth(rt.method, rt.target, rt.body, auth)
				if rec.Code != http.StatusUnauthorized || rec.Body.String() != unauthorizedBody {
					t.Fatalf("got %d %q, want 401", rec.Code, rec.Body.String())
				}
				if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Errorf("WWW-Authenticate = %q", got)
				}
				assertNoStore(t, rec)
				if len(e.st.Links()) != 0 {
					t.Error("unauthenticated request changed state")
				}
				if _, err := e.st.GetChama(context.Background()); !errors.Is(err, store.ErrChamaNotFound) {
					t.Error("unauthenticated request created a chama")
				}
			})
		}
	}
}

func TestRegistryWrongMethod(t *testing.T) {
	h := NewRegistry(store.NewFake(), testAPIToken, testShortCode, nil, quietLogger())
	calls := map[string]http.HandlerFunc{
		http.MethodGet:    h.SetLink, // SetLink is PUT only
		http.MethodPost:   h.Chama,
		http.MethodPut:    h.CreateMember,
		http.MethodDelete: h.UpdateMember,
		http.MethodPatch:  h.ClearLink,
	}
	for method, call := range calls {
		req := httptest.NewRequest(method, "/x", nil)
		req.Header.Set("Authorization", "Bearer "+testAPIToken)
		rec := httptest.NewRecorder()
		call(rec, req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") == "" {
			t.Errorf("%s: got %d Allow=%q, want 405", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
}

func TestChamaPutThenGetGolden(t *testing.T) {
	e := newRegEnv(t, testShortCode)
	assertErrorCode(t, e.do(http.MethodGet, "/api/chama", ""), http.StatusNotFound, codeChamaNotFound)

	created := e.putChama(t, `{"name":"  Umoja   Women Group ","monthly_contribution_cents":200000}`, http.StatusCreated)
	if created.Name != "Umoja Women Group" || created.ShortCode != testShortCode ||
		created.MonthlyContributionCents == nil || *created.MonthlyContributionCents != 200000 {
		t.Fatalf("created = %+v", created)
	}

	*e.now = fixedNow.Add(time.Hour) // created_at must not change on update
	updated := e.putChama(t, `{"name":"Umoja Group","monthly_contribution_cents":250000}`, http.StatusOK)
	if updated.ID != created.ID || updated.CreatedAt != created.CreatedAt || updated.Name != "Umoja Group" {
		t.Fatalf("updated = %+v (created %+v)", updated, created)
	}

	rec := e.do(http.MethodGet, "/api/chama", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d", rec.Code)
	}
	assertNoStore(t, rec)
	assertGolden(t, "chama_response.golden.json", rec.Body.Bytes())

	cleared := e.putChama(t, `{"name":"Umoja Group","monthly_contribution_cents":null}`, http.StatusOK)
	if cleared.MonthlyContributionCents != nil {
		t.Errorf("contribution not cleared: %+v", cleared)
	}
	if !strings.Contains(e.do(http.MethodGet, "/api/chama", "").Body.String(), `"monthly_contribution_cents":null`) {
		t.Error("null contribution must encode as null")
	}
	if strings.Contains(e.logs.String(), "Umoja") {
		t.Errorf("logs leak the chama name: %s", e.logs.String())
	}
}

func TestPutChamaErrors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "malformed", body: `{"name":`, wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "empty body", body: ``, wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "unknown field", body: `{"name":"C","monthly_contribution_cents":null,"x":1}`, wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "trailing object", body: `{"name":"C","monthly_contribution_cents":null}{}`, wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "trailing garbage", body: `{"name":"C","monthly_contribution_cents":null} x`, wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "too large", body: `{"name":"C","monthly_contribution_cents":null}` + strings.Repeat(" ", MaxJSONBodyBytes), wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "name not a string", body: `{"name":5,"monthly_contribution_cents":null}`, wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "contribution missing", body: `{"name":"C1"}`, wantStatus: 400, wantCode: codeInvalidJSON},
		{name: "name missing", body: `{"monthly_contribution_cents":null}`, wantStatus: 400, wantCode: codeInvalidName},
		{name: "name null", body: `{"name":null,"monthly_contribution_cents":null}`, wantStatus: 400, wantCode: codeInvalidName},
		{name: "name blank", body: `{"name":"   ","monthly_contribution_cents":null}`, wantStatus: 400, wantCode: codeInvalidName},
		{name: "name too long", body: `{"name":"` + strings.Repeat("a", 81) + `","monthly_contribution_cents":null}`, wantStatus: 400, wantCode: codeInvalidName},
		{name: "name control", body: `{"name":"Chama\u0000","monthly_contribution_cents":null}`, wantStatus: 400, wantCode: codeInvalidName},
		{name: "float contribution", body: `{"name":"Chama","monthly_contribution_cents":1500.5}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "float with zero fraction", body: `{"name":"Chama","monthly_contribution_cents":1500.0}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "exponent", body: `{"name":"Chama","monthly_contribution_cents":1e5}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "string amount", body: `{"name":"Chama","monthly_contribution_cents":"1500"}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "bool amount", body: `{"name":"Chama","monthly_contribution_cents":true}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "zero", body: `{"name":"Chama","monthly_contribution_cents":0}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "negative", body: `{"name":"Chama","monthly_contribution_cents":-100}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "over max", body: `{"name":"Chama","monthly_contribution_cents":10000000001}`, wantStatus: 400, wantCode: codeInvalidAmount},
		{name: "overflow", body: `{"name":"Chama","monthly_contribution_cents":99999999999999999999}`, wantStatus: 400, wantCode: codeInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRegEnv(t, testShortCode)
			assertErrorCode(t, e.do(http.MethodPut, "/api/chama", tt.body), tt.wantStatus, tt.wantCode)
			if _, err := e.st.GetChama(context.Background()); !errors.Is(err, store.ErrChamaNotFound) {
				t.Error("rejected request created a chama")
			}
		})
	}
}

func TestPutChamaBoundaryAndNotConfigured(t *testing.T) {
	e := newRegEnv(t, testShortCode)
	c := e.putChama(t, `{"name":"Chama","monthly_contribution_cents":10000000000}`, http.StatusCreated)
	if *c.MonthlyContributionCents != MaxContributionCents {
		t.Errorf("max contribution = %d", *c.MonthlyContributionCents)
	}
	e.putChama(t, `{"name":"Chama","monthly_contribution_cents":1}`, http.StatusOK)

	nc := newRegEnv(t, "")
	assertErrorCode(t, nc.do(http.MethodPut, "/api/chama", `{"name":"Chama","monthly_contribution_cents":null}`),
		http.StatusServiceUnavailable, codeNotConfigured)
}

func TestMembersListGolden(t *testing.T) {
	e := newRegEnv(t, testShortCode)
	rec := e.do(http.MethodGet, "/api/members", "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"members":[]}` {
		t.Fatalf("no chama: got %d %s", rec.Code, rec.Body.String())
	}

	e.putChama(t, `{"name":"Chama","monthly_contribution_cents":null}`, http.StatusCreated)
	rec = e.do(http.MethodGet, "/api/members", "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"members":[]}` {
		t.Fatalf("no members: got %d %s", rec.Code, rec.Body.String())
	}

	peter := e.createMember(t, "peter Otieno")
	*e.now = fixedNow.Add(time.Minute)
	e.createMember(t, "Jane Wanjiru Kamau")
	mary := e.createMember(t, "Mary Achieng")
	e.createMember(t, "Grace Akinyi")
	e.createMember(t, "grace akinyi") // same lower-cased name: sorted by id
	*e.now = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	if rec := e.do(http.MethodPatch, fmt.Sprintf("/api/members/%d", mary.ID), `{"archived":true}`); rec.Code != http.StatusOK {
		t.Fatalf("archive: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodGet, "/api/members?include_archived=true", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	assertNoStore(t, rec)
	assertGolden(t, "members_response.golden.json", rec.Body.Bytes())

	for _, q := range []string{"", "?include_archived=false", "?include_archived=yes"} {
		var resp MembersResponse
		rec := e.do(http.MethodGet, "/api/members"+q, "")
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Members) != 4 {
			t.Errorf("%q: %d members, want 4 active", q, len(resp.Members))
		}
		for _, m := range resp.Members {
			if m.Archived || m.ArchivedAt != nil {
				t.Errorf("%q: archived member listed: %+v", q, m)
			}
		}
		if resp.Members[len(resp.Members)-1].ID != peter.ID {
			t.Errorf("%q: not sorted case-insensitively: %+v", q, resp.Members)
		}
	}
}

func TestCreateMember(t *testing.T) {
	e := newRegEnv(t, testShortCode)
	assertErrorCode(t, e.do(http.MethodPost, "/api/members", `{"name":"Jane Kamau"}`), http.StatusConflict, codeChamaNotFound)
	e.putChama(t, `{"name":"Chama","monthly_contribution_cents":null}`, http.StatusCreated)

	rec := e.do(http.MethodPost, "/api/members", `{"name":" Jane   Kamau "}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	assertNoStore(t, rec)
	var jane MemberJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &jane); err != nil {
		t.Fatal(err)
	}
	if jane.Name != "Jane Kamau" || jane.Archived || jane.ArchivedAt != nil || jane.ID != 1 {
		t.Errorf("jane = %+v", jane)
	}

	// Same MatchKey (case, order, punctuation) is a duplicate.
	assertErrorCode(t, e.do(http.MethodPost, "/api/members", `{"name":"KAMAU, jane"}`), http.StatusConflict, codeDuplicateName)
	assertErrorCode(t, e.do(http.MethodPost, "/api/members", `{"name":"Kamau Jane","allow_duplicate_name":false}`), http.StatusConflict, codeDuplicateName)
	if rec := e.do(http.MethodPost, "/api/members", `{"name":"KAMAU, jane","allow_duplicate_name":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("allow duplicate = %d %s", rec.Code, rec.Body.String())
	}

	// A name only used by an archived member is free.
	mary := e.createMember(t, "Mary Achieng")
	if rec := e.do(http.MethodPatch, fmt.Sprintf("/api/members/%d", mary.ID), `{"archived":true}`); rec.Code != http.StatusOK {
		t.Fatalf("archive = %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, "/api/members", `{"name":"mary achieng"}`); rec.Code != http.StatusCreated {
		t.Fatalf("dup of archived = %d %s", rec.Code, rec.Body.String())
	}

	errs := []struct {
		name, body string
		code       string
	}{
		{"malformed", `{`, codeInvalidJSON},
		{"unknown field", `{"name":"A Bc","admin":true}`, codeInvalidJSON},
		{"trailing", `{"name":"A Bc"}{}`, codeInvalidJSON},
		{"flag not bool", `{"name":"A Bc","allow_duplicate_name":"yes"}`, codeInvalidJSON},
		{"too large", `{"name":"` + strings.Repeat("a", MaxJSONBodyBytes) + `"}`, codeInvalidJSON},
		{"missing name", `{}`, codeInvalidName},
		{"initials only", `{"name":"J K"}`, codeInvalidName},
		{"too long", `{"name":"` + strings.Repeat("ab ", 30) + `"}`, codeInvalidName},
	}
	for _, tt := range errs {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorCode(t, e.do(http.MethodPost, "/api/members", tt.body), http.StatusBadRequest, tt.code)
		})
	}
}

func TestCreateMemberLimit(t *testing.T) {
	e := newRegEnv(t, testShortCode)
	ch := e.putChama(t, `{"name":"Chama","monthly_contribution_cents":null}`, http.StatusCreated)
	ctx := context.Background()
	for i := 0; i < MaxMembers; i++ {
		name := fmt.Sprintf("Member %04d", i)
		m, err := e.st.CreateMember(ctx, ch.ID, name, members.MatchKey(name))
		if err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 { // archived members count too
			if _, err := e.st.UpdateMember(ctx, ch.ID, m.ID, members.Patch{Archived: ptrTo(true), At: fixedNow}); err != nil {
				t.Fatal(err)
			}
		}
	}
	assertErrorCode(t, e.do(http.MethodPost, "/api/members", `{"name":"One Too Many"}`), http.StatusUnprocessableEntity, codeMemberLimit)
}

func TestUpdateMember(t *testing.T) {
	e := newRegEnv(t, testShortCode)
	assertErrorCode(t, e.do(http.MethodPatch, "/api/members/1", `{"archived":true}`), http.StatusNotFound, codeMemberNotFound)
	e.putChama(t, `{"name":"Chama","monthly_contribution_cents":null}`, http.StatusCreated)
	jane := e.createMember(t, "Jane Kamau")
	john := e.createMember(t, "John Doe")
	path := func(id int64) string { return fmt.Sprintf("/api/members/%d", id) }
	decode := func(rec *httptest.ResponseRecorder) MemberJSON {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH = %d %s", rec.Code, rec.Body.String())
		}
		assertNoStore(t, rec)
		var m MemberJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	// Rename; renaming to your own key is not a duplicate.
	if m := decode(e.do(http.MethodPatch, path(jane.ID), `{"name":"jane  kamau"}`)); m.Name != "jane kamau" {
		t.Errorf("rename = %+v", m)
	}
	assertErrorCode(t, e.do(http.MethodPatch, path(john.ID), `{"name":"Kamau Jane"}`), http.StatusConflict, codeDuplicateName)
	if m := decode(e.do(http.MethodPatch, path(john.ID), `{"name":"Kamau Jane","allow_duplicate_name":true}`)); m.Name != "Kamau Jane" {
		t.Errorf("allowed duplicate rename = %+v", m)
	}

	// Archive is idempotent and keeps the first archived_at.
	*e.now = time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	first := decode(e.do(http.MethodPatch, path(jane.ID), `{"archived":true}`))
	if !first.Archived || first.ArchivedAt == nil || *first.ArchivedAt != "2026-12-10T09:00:00+03:00" {
		t.Fatalf("archive = %+v", first)
	}
	*e.now = e.now.Add(48 * time.Hour)
	again := decode(e.do(http.MethodPatch, path(jane.ID), `{"archived":true}`))
	if again.ArchivedAt == nil || *again.ArchivedAt != *first.ArchivedAt {
		t.Errorf("re-archive changed archived_at: %+v", again)
	}
	if un := decode(e.do(http.MethodPatch, path(jane.ID), `{"archived":false}`)); un.Archived || un.ArchivedAt != nil {
		t.Errorf("unarchive = %+v", un)
	}
	if both := decode(e.do(http.MethodPatch, path(jane.ID), `{"name":"Jane Wanjiru Kamau","archived":true}`)); both.Name != "Jane Wanjiru Kamau" || !both.Archived {
		t.Errorf("rename+archive = %+v", both)
	}

	errs := []struct {
		name, target, body string
		status             int
		code               string
	}{
		{"empty patch", path(jane.ID), `{}`, 400, codeInvalidJSON},
		{"null fields", path(jane.ID), `{"name":null,"archived":null}`, 400, codeInvalidJSON},
		{"only flag", path(jane.ID), `{"allow_duplicate_name":true}`, 400, codeInvalidJSON},
		{"unknown field", path(jane.ID), `{"archived":true,"x":1}`, 400, codeInvalidJSON},
		{"trailing", path(jane.ID), `{"archived":true}{}`, 400, codeInvalidJSON},
		{"archived not bool", path(jane.ID), `{"archived":"yes"}`, 400, codeInvalidJSON},
		{"bad name", path(jane.ID), `{"name":"J"}`, 400, codeInvalidName},
		{"id not a number", "/api/members/abc", `{"archived":true}`, 400, codeInvalidID},
		{"id zero", "/api/members/0", `{"archived":true}`, 400, codeInvalidID},
		{"id negative", "/api/members/-1", `{"archived":true}`, 400, codeInvalidID},
		{"id plus sign", "/api/members/+1", `{"archived":true}`, 400, codeInvalidID},
		{"id overflow", "/api/members/99999999999999999999", `{"archived":true}`, 400, codeInvalidID},
		{"missing member archive", path(999), `{"archived":true}`, 404, codeMemberNotFound},
		{"missing member rename", path(999), `{"name":"Nobody Here"}`, 404, codeMemberNotFound},
	}
	for _, tt := range errs {
		t.Run(tt.name, func(t *testing.T) {
			assertErrorCode(t, e.do(http.MethodPatch, tt.target, tt.body), tt.status, tt.code)
		})
	}
}

func TestRegistryStoreErrors(t *testing.T) {
	const secretName = "Zawadi Secretname"
	for _, rt := range registryRoutes {
		t.Run(rt.method+" "+rt.target, func(t *testing.T) {
			e := newRegEnv(t, testShortCode)
			e.st.RegistryErr = errors.New("db down")
			body := strings.ReplaceAll(rt.body, `"Jane Kamau"`, `"`+secretName+`"`)
			rec := e.do(rt.method, rt.target, body)
			assertErrorCode(t, rec, http.StatusInternalServerError, codeInternal)
			if rec.Body.String() != `{"error":"internal error","code":"internal"}` {
				t.Errorf("body = %s", rec.Body.String())
			}
			if !strings.Contains(e.logs.String(), "db down") {
				t.Errorf("error not logged: %s", e.logs.String())
			}
			if strings.Contains(e.logs.String(), "Zawadi") {
				t.Errorf("logs leak a name: %s", e.logs.String())
			}
		})
	}
}

// blockingRegistry blocks every call until its context is done.
type blockingRegistry struct{}

func (blockingRegistry) GetChama(ctx context.Context) (members.Chama, error) {
	<-ctx.Done()
	return members.Chama{}, ctx.Err()
}

func (blockingRegistry) UpsertChama(ctx context.Context, _ string, _ *int64, _ string) (members.Chama, bool, error) {
	<-ctx.Done()
	return members.Chama{}, false, ctx.Err()
}

func (blockingRegistry) ListMembers(ctx context.Context, _ int64) ([]members.Member, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (blockingRegistry) GetMember(ctx context.Context, _, _ int64) (members.Member, error) {
	<-ctx.Done()
	return members.Member{}, ctx.Err()
}

func (blockingRegistry) CreateMember(ctx context.Context, _ int64, _, _ string) (members.Member, error) {
	<-ctx.Done()
	return members.Member{}, ctx.Err()
}

func (blockingRegistry) UpdateMember(ctx context.Context, _, _ int64, _ members.Patch) (members.Member, error) {
	<-ctx.Done()
	return members.Member{}, ctx.Err()
}

func (blockingRegistry) SetLink(ctx context.Context, _ string, _ *int64) error {
	<-ctx.Done()
	return ctx.Err()
}

func (blockingRegistry) DeleteLink(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func (blockingRegistry) ListLinksRange(ctx context.Context, _, _ time.Time) (map[string]members.Link, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

var _ store.Registry = blockingRegistry{}

func TestRegistryStoreTimeout(t *testing.T) {
	logs := &bytes.Buffer{}
	h := NewRegistry(blockingRegistry{}, testAPIToken, testShortCode, nil, slog.New(slog.NewTextHandler(logs, nil)))
	if h.timeout != storeTimeout {
		t.Fatalf("default timeout = %v, want %v", h.timeout, storeTimeout)
	}
	h.timeout = 20 * time.Millisecond
	mux := registryMux(h)
	for _, rt := range registryRoutes {
		t.Run(rt.method+" "+rt.target, func(t *testing.T) {
			req := httptest.NewRequest(rt.method, rt.target, strings.NewReader(rt.body))
			req.Header.Set("Authorization", "Bearer "+testAPIToken)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			assertErrorCode(t, rec, http.StatusInternalServerError, codeInternal)
		})
	}
	if !strings.Contains(logs.String(), context.DeadlineExceeded.Error()) {
		t.Errorf("deadline not logged: %s", logs.String())
	}
}
