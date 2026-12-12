package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// decodeGoldenStrict decodes a server golden file into out rejecting
// unknown fields, then checks that re-encoding out reproduces the file.
func decodeGoldenStrict(t *testing.T, name string, out any) {
	t.Helper()
	golden, err := os.ReadFile(filepath.Join(goldenDir, name))
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(golden))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		t.Fatalf("decode %s strictly: %v", name, err)
	}
	again, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if canonicalJSON(t, golden) != canonicalJSON(t, again) {
		t.Errorf("%s round trip mismatch:\n got %s\nwant %s", name, again, golden)
	}
}

func canonicalJSON(t *testing.T, b []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(out)
}

func TestContractPaymentsWithMembersGolden(t *testing.T) {
	var rep Report
	decodeGoldenStrict(t, "payments_with_members.golden.json", &rep)
	if rep.UnmatchedCount != 3 || rep.UnmatchedTotalCents != 165000 || len(rep.ByMember) != 6 {
		t.Fatalf("report = %+v", rep)
	}
	matches := map[string]int{}
	for _, p := range rep.Payments {
		matches[p.Match]++
	}
	want := map[string]int{MatchAuto: 3, MatchLinked: 1, MatchAmbiguous: 1, MatchUnmatched: 2, MatchExcluded: 1}
	for k, v := range want {
		if matches[k] != v {
			t.Errorf("match %s = %d, want %d", k, matches[k], v)
		}
	}
	var peter, mary *MemberTotal
	for i := range rep.ByMember {
		switch rep.ByMember[i].Name {
		case "Peter Otieno":
			peter = &rep.ByMember[i]
		case "Mary Achieng":
			mary = &rep.ByMember[i]
		}
	}
	if peter == nil || peter.ExpectedCents == nil || *peter.ExpectedCents != 200000 || *peter.BalanceCents != 0 {
		t.Errorf("peter = %+v", peter)
	}
	if mary == nil || !mary.Archived || mary.ExpectedCents != nil || mary.BalanceCents != nil {
		t.Errorf("mary = %+v", mary)
	}
}

func TestContractChamaGolden(t *testing.T) {
	var ch Chama
	decodeGoldenStrict(t, "chama_response.golden.json", &ch)
	if ch.ID != 1 || ch.Name == "" || ch.ShortCode != "600000" || ch.MonthlyContributionCents == nil || ch.CreatedAt.IsZero() {
		t.Errorf("chama = %+v", ch)
	}
}

func TestContractMembersGolden(t *testing.T) {
	var resp MembersResponse
	decodeGoldenStrict(t, "members_response.golden.json", &resp)
	if len(resp.Members) == 0 {
		t.Fatal("no members in golden")
	}
	archived := 0
	for _, m := range resp.Members {
		if m.Archived != (m.ArchivedAt != nil) {
			t.Errorf("archived flag and time disagree: %+v", m)
		}
		if m.Archived {
			archived++
		}
	}
	if archived != 1 {
		t.Errorf("archived members = %d, want 1", archived)
	}
}

// recorded is one request seen by the fake server.
type recorded struct {
	method, path, query, auth, contentType, body string
}

// registryServer answers every request with status and body, recording it.
func registryServer(t *testing.T, status int, body string) (*httptest.Server, *recorded) {
	t.Helper()
	rec := &recorded{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		*rec = recorded{
			method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery,
			auth: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type"), body: string(b),
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

const (
	chamaJSON  = `{"id":1,"name":"Umoja","short_code":"600000","monthly_contribution_cents":200000,"created_at":"2026-12-15T12:00:00+03:00"}`
	memberJSON = `{"id":7,"name":"Jane Kamau","archived":false,"archived_at":null,"created_at":"2026-12-15T12:00:00+03:00"}`
)

func i64(v int64) *int64 { return &v }

func TestRegistryRequests(t *testing.T) {
	name := "Jane W Kamau"
	archived := true
	tests := []struct {
		name       string
		status     int
		respBody   string
		call       func(c *Client) error
		wantMethod string
		wantPath   string
		wantQuery  string
		wantBody   string // "" means no body
	}{
		{
			name: "GetChama", status: 200, respBody: chamaJSON,
			call: func(c *Client) error {
				ch, err := c.GetChama(context.Background())
				if err == nil && (ch.Name != "Umoja" || *ch.MonthlyContributionCents != 200000) {
					return fmt.Errorf("chama = %+v", ch)
				}
				return err
			},
			wantMethod: "GET", wantPath: "/api/chama",
		},
		{
			name: "PutChama with contribution", status: 201, respBody: chamaJSON,
			call: func(c *Client) error {
				_, err := c.PutChama(context.Background(), "Umoja", i64(200000))
				return err
			},
			wantMethod: "PUT", wantPath: "/api/chama",
			wantBody: `{"name":"Umoja","monthly_contribution_cents":200000}`,
		},
		{
			name: "PutChama sends null contribution", status: 200, respBody: chamaJSON,
			call: func(c *Client) error {
				_, err := c.PutChama(context.Background(), "Umoja", nil)
				return err
			},
			wantMethod: "PUT", wantPath: "/api/chama",
			wantBody: `{"name":"Umoja","monthly_contribution_cents":null}`,
		},
		{
			name: "ListMembers active", status: 200, respBody: `{"members":[` + memberJSON + `]}`,
			call: func(c *Client) error {
				ms, err := c.ListMembers(context.Background(), false)
				if err == nil && (len(ms) != 1 || ms[0].ID != 7) {
					return fmt.Errorf("members = %+v", ms)
				}
				return err
			},
			wantMethod: "GET", wantPath: "/api/members", wantQuery: "include_archived=false",
		},
		{
			name: "ListMembers archived, empty is non-nil", status: 200, respBody: `{"members":[]}`,
			call: func(c *Client) error {
				ms, err := c.ListMembers(context.Background(), true)
				if err == nil && ms == nil {
					return errors.New("nil members slice")
				}
				return err
			},
			wantMethod: "GET", wantPath: "/api/members", wantQuery: "include_archived=true",
		},
		{
			name: "CreateMember", status: 201, respBody: memberJSON,
			call: func(c *Client) error {
				m, err := c.CreateMember(context.Background(), "Jane Kamau", false)
				if err == nil && m.ID != 7 {
					return fmt.Errorf("member = %+v", m)
				}
				return err
			},
			wantMethod: "POST", wantPath: "/api/members",
			wantBody: `{"name":"Jane Kamau","allow_duplicate_name":false}`,
		},
		{
			name: "CreateMember allow duplicate", status: 201, respBody: memberJSON,
			call: func(c *Client) error {
				_, err := c.CreateMember(context.Background(), "Jane Kamau", true)
				return err
			},
			wantMethod: "POST", wantPath: "/api/members",
			wantBody: `{"name":"Jane Kamau","allow_duplicate_name":true}`,
		},
		{
			name: "UpdateMember rename", status: 200, respBody: memberJSON,
			call: func(c *Client) error {
				_, err := c.UpdateMember(context.Background(), 7, &name, nil, false)
				return err
			},
			wantMethod: "PATCH", wantPath: "/api/members/7", wantBody: `{"name":"Jane W Kamau"}`,
		},
		{
			name: "UpdateMember archive with dup flag", status: 200, respBody: memberJSON,
			call: func(c *Client) error {
				_, err := c.UpdateMember(context.Background(), 7, &name, &archived, true)
				return err
			},
			wantMethod: "PATCH", wantPath: "/api/members/7",
			wantBody: `{"name":"Jane W Kamau","archived":true,"allow_duplicate_name":true}`,
		},
		{
			name: "SetLink member", status: 200, respBody: `{"trans_id":"RKTQDM7W6S","member_id":7,"match":"linked"}`,
			call: func(c *Client) error {
				res, err := c.SetLink(context.Background(), "RKTQDM7W6S", i64(7))
				if err == nil && (res.Match != MatchLinked || *res.MemberID != 7) {
					return fmt.Errorf("result = %+v", res)
				}
				return err
			},
			wantMethod: "PUT", wantPath: "/api/payments/RKTQDM7W6S/link", wantBody: `{"member_id":7}`,
		},
		{
			name: "SetLink excluded", status: 200, respBody: `{"trans_id":"RKTQDM7W6S","member_id":null,"match":"excluded"}`,
			call: func(c *Client) error {
				_, err := c.SetLink(context.Background(), "RKTQDM7W6S", nil)
				return err
			},
			wantMethod: "PUT", wantPath: "/api/payments/RKTQDM7W6S/link", wantBody: `{"member_id":null}`,
		},
		{
			name: "SetLink escapes trans id", status: 200, respBody: `{"trans_id":"x","member_id":null,"match":"excluded"}`,
			call: func(c *Client) error {
				_, err := c.SetLink(context.Background(), "A/B?C", nil)
				return err
			},
			wantMethod: "PUT", wantPath: "/api/payments/A%2FB%3FC/link", wantBody: `{"member_id":null}`,
		},
		{
			name: "ClearLink", status: 204, respBody: "",
			call:       func(c *Client) error { return c.ClearLink(context.Background(), "RKTQDM7W6S") },
			wantMethod: "DELETE", wantPath: "/api/payments/RKTQDM7W6S/link",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, rec := registryServer(t, tt.status, tt.respBody)
			if err := tt.call(newTestClient(t, srv)); err != nil {
				t.Fatalf("call: %v", err)
			}
			if rec.method != tt.wantMethod || rec.path != tt.wantPath || rec.query != tt.wantQuery {
				t.Errorf("request = %s %s?%s, want %s %s?%s", rec.method, rec.path, rec.query, tt.wantMethod, tt.wantPath, tt.wantQuery)
			}
			if rec.auth != "Bearer "+testToken {
				t.Errorf("Authorization = %q", rec.auth)
			}
			if rec.body != tt.wantBody {
				t.Errorf("body = %q, want %q", rec.body, tt.wantBody)
			}
			wantCT := ""
			if tt.wantBody != "" {
				wantCT = "application/json"
			}
			if rec.contentType != wantCT {
				t.Errorf("Content-Type = %q, want %q", rec.contentType, wantCT)
			}
		})
	}
}

func TestRegistryErrors(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		call      func(c *Client) error
		check     func(t *testing.T, err error)
		wantAsAPI bool
	}{
		{
			name: "401", status: 401, body: `{"error":"unauthorized"}`,
			call: func(c *Client) error { _, err := c.GetChama(context.Background()); return err },
			check: func(t *testing.T, err error) {
				if !errors.Is(err, ErrUnauthorized) {
					t.Errorf("err = %v, want ErrUnauthorized", err)
				}
			},
		},
		{
			name: "404 chama", status: 404, body: `{"error":"chama not set up","code":"chama_not_found"}`,
			call: func(c *Client) error { _, err := c.GetChama(context.Background()); return err },
			check: func(t *testing.T, err error) {
				if !errors.Is(err, ErrChamaNotFound) {
					t.Errorf("err = %v, want ErrChamaNotFound", err)
				}
			},
			wantAsAPI: true,
		},
		{
			name: "409 chama", status: 409, body: `{"error":"chama not set up","code":"chama_not_found"}`,
			call: func(c *Client) error { _, err := c.CreateMember(context.Background(), "Jane Kamau", false); return err },
			check: func(t *testing.T, err error) {
				if !errors.Is(err, ErrChamaNotFound) {
					t.Errorf("err = %v, want ErrChamaNotFound", err)
				}
			},
			wantAsAPI: true,
		},
		{
			name: "409 duplicate", status: 409, body: `{"error":"an active member already has this name","code":"duplicate_name"}`,
			call: func(c *Client) error { _, err := c.CreateMember(context.Background(), "Jane Kamau", false); return err },
			check: func(t *testing.T, err error) {
				var ae *APIError
				if !errors.As(err, &ae) || ae.Status != 409 || ae.Code != CodeDuplicateName || ae.Message != "an active member already has this name" {
					t.Errorf("err = %#v", err)
				}
				if errors.Is(err, ErrChamaNotFound) {
					t.Error("duplicate matched ErrChamaNotFound")
				}
			},
			wantAsAPI: true,
		},
		{
			name: "422", status: 422, body: `{"error":"member does not exist","code":"invalid_member"}`,
			call: func(c *Client) error { _, err := c.SetLink(context.Background(), "RKTQDM7W6S", i64(9)); return err },
			check: func(t *testing.T, err error) {
				var ae *APIError
				if !errors.As(err, &ae) || ae.Status != 422 || ae.Code != "invalid_member" {
					t.Errorf("err = %#v", err)
				}
			},
			wantAsAPI: true,
		},
		{
			name: "404 other code is not chama", status: 404, body: `{"error":"member not found","code":"member_not_found"}`,
			call: func(c *Client) error {
				_, err := c.UpdateMember(context.Background(), 9, nil, ptrBool(true), false)
				return err
			},
			check: func(t *testing.T, err error) {
				if errors.Is(err, ErrChamaNotFound) {
					t.Error("member_not_found matched ErrChamaNotFound")
				}
			},
			wantAsAPI: true,
		},
		{
			name: "500 non-JSON falls back to status text", status: 500, body: `oops`,
			call: func(c *Client) error { return c.ClearLink(context.Background(), "RKTQDM7W6S") },
			check: func(t *testing.T, err error) {
				var ae *APIError
				if !errors.As(err, &ae) || ae.Status != 500 || ae.Code != "" || ae.Message != "Internal Server Error" {
					t.Errorf("err = %#v", err)
				}
			},
			wantAsAPI: true,
		},
		{
			name: "200 malformed JSON", status: 200, body: `{"id":`,
			call: func(c *Client) error { _, err := c.GetChama(context.Background()); return err },
			check: func(t *testing.T, err error) {
				if err == nil || !strings.Contains(err.Error(), "decode") {
					t.Errorf("err = %v", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := registryServer(t, tt.status, tt.body)
			err := tt.call(newTestClient(t, srv))
			if err == nil {
				t.Fatal("nil error")
			}
			if strings.Contains(err.Error(), testToken) {
				t.Errorf("error leaks token: %v", err)
			}
			var ae *APIError
			if errors.As(err, &ae) != tt.wantAsAPI {
				t.Errorf("errors.As(*APIError) = %v, want %v (%v)", !tt.wantAsAPI, tt.wantAsAPI, err)
			}
			tt.check(t, err)
		})
	}
}

func ptrBool(v bool) *bool { return &v }

func TestRegistryTransportErrorHidesToken(t *testing.T) {
	srv, _ := registryServer(t, 200, chamaJSON)
	c := newTestClient(t, srv)
	srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.GetChama(ctx)
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v", err)
	}
}

func TestReportMemberFieldsRoundTrip(t *testing.T) {
	// Unused fields of older reports decode to zero values.
	var rep Report
	if err := json.Unmarshal([]byte(`{"from":"2026-12-01","to":"2026-12-31","total_cents":0,"count":0,"by_payer":[],"payments":[{"trans_id":"X","name":"A","amount_cents":1,"trans_time":"2026-12-01T09:00:00+03:00","short_code":"1"}]}`), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Payments[0].Match != "" || rep.ByMember != nil {
		t.Errorf("rep = %+v", rep)
	}
}
