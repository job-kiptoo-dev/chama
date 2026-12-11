package daraja

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Obviously fake credentials.
const (
	testKey         = "fake-consumer-key"
	testSecret      = "fake-consumer-secret"
	testAccessToken = "fake-access-token-123"
	testPathToken   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// fakeDaraja records the last request and answers with a canned response.
type fakeDaraja struct {
	t          *testing.T
	status     int
	body       string
	lastPath   string
	lastQuery  string
	lastMethod string
	lastAuth   string
	lastCT     string
	lastBody   []byte
	user, pass string
	basicOK    bool
}

func (f *fakeDaraja) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.lastPath, f.lastQuery, f.lastMethod = r.URL.Path, r.URL.RawQuery, r.Method
	f.lastAuth, f.lastCT = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
	f.user, f.pass, f.basicOK = r.BasicAuth()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("read body: %v", err)
	}
	f.lastBody = b
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.status)
	if _, err := io.WriteString(w, f.body); err != nil {
		f.t.Errorf("write body: %v", err)
	}
}

func newFake(t *testing.T, status int, body string) (*fakeDaraja, *Client) {
	t.Helper()
	f := &fakeDaraja{t: t, status: status, body: body}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, NewClient(srv.URL+"/", testKey, testSecret, srv.Client())
}

func assertNoSecrets(t *testing.T, s string) {
	t.Helper()
	for _, secret := range []string{testKey, testSecret, testAccessToken} {
		if strings.Contains(s, secret) {
			t.Errorf("%q leaks a secret", s)
		}
	}
}

func TestToken(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantToken string
		wantErr   string
		wantAPI   bool
	}{
		{name: "ok", status: 200, body: `{"access_token":"` + testAccessToken + `","expires_in":"3599"}`, wantToken: testAccessToken},
		{name: "empty token", status: 200, body: `{"access_token":""}`, wantErr: ErrEmptyToken.Error()},
		{name: "invalid json", status: 200, body: `nope`, wantErr: "daraja: oauth: decode response: invalid JSON"},
		{
			name: "400 with errorMessage", status: 400,
			body:    `{"requestId":"r1","errorCode":"400.008.01","errorMessage":"Invalid Authentication passed for ` + testSecret + `"}`,
			wantErr: "daraja: oauth: HTTP 400 400.008.01: Invalid Authentication passed for [redacted]", wantAPI: true,
		},
		{name: "500 html", status: 500, body: `<html>oops</html>`, wantErr: "daraja: oauth: HTTP 500", wantAPI: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := newFake(t, tt.status, tt.body)
			got, err := c.Token(context.Background())
			if f.lastMethod != http.MethodGet || f.lastPath != "/oauth/v1/generate" || f.lastQuery != "grant_type=client_credentials" {
				t.Errorf("request = %s %s?%s", f.lastMethod, f.lastPath, f.lastQuery)
			}
			if !f.basicOK || f.user != testKey || f.pass != testSecret {
				t.Errorf("basic auth = %v %q", f.basicOK, f.user)
			}
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				var apiErr *APIError
				if errors.As(err, &apiErr) != tt.wantAPI {
					t.Errorf("APIError = %v, want %v", !tt.wantAPI, tt.wantAPI)
				}
				assertNoSecrets(t, err.Error())
				return
			}
			if err != nil || got != tt.wantToken {
				t.Fatalf("Token() = %q, %v", got, err)
			}
		})
	}
}

func TestRegisterURL(t *testing.T) {
	okBody := `{"OriginatorCoversationID":"o1","ResponseCode":"0","ResponseDescription":"Success"}`
	tests := []struct {
		name     string
		version  string
		status   int
		body     string
		wantPath string
		wantErr  string
	}{
		{name: "v2", version: "v2", status: 200, body: okBody, wantPath: "/mpesa/c2b/v2/registerurl"},
		{name: "v1", version: "v1", status: 200, body: okBody, wantPath: "/mpesa/c2b/v1/registerurl"},
		{name: "bad version", version: "v3", wantErr: ErrBadVersion.Error()},
		{
			name: "duplicate registration", version: "v2", status: 500, wantPath: "/mpesa/c2b/v2/registerurl",
			body:    `{"errorCode":"500.003.1001","errorMessage":"URLs are already registered"}`,
			wantErr: "daraja: registerurl v2: HTTP 500 500.003.1001: URLs are already registered",
		},
		{
			name: "token echoed", version: "v2", status: 401, wantPath: "/mpesa/c2b/v2/registerurl",
			body:    `{"errorCode":"404.001.03","errorMessage":"Invalid Access Token ` + testAccessToken + `"}`,
			wantErr: "daraja: registerurl v2: HTTP 401 404.001.03: Invalid Access Token [redacted]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := newFake(t, tt.status, tt.body)
			req := NewRegisterURLRequest("600000", "https://x.example/hooks/c2b/t/confirmation", "https://x.example/hooks/c2b/t/validation")
			resp, err := c.RegisterURL(context.Background(), testAccessToken, tt.version, req)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				assertNoSecrets(t, err.Error())
				if tt.wantPath == "" && f.lastMethod != "" {
					t.Error("bad version must not call Daraja")
				}
				return
			}
			if err != nil {
				t.Fatalf("RegisterURL: %v", err)
			}
			if resp.ResponseCode != "0" || resp.OriginatorConversationID != "o1" {
				t.Errorf("resp = %+v", resp)
			}
			if f.lastMethod != http.MethodPost || f.lastPath != tt.wantPath {
				t.Errorf("request = %s %s", f.lastMethod, f.lastPath)
			}
			if f.lastAuth != "Bearer "+testAccessToken || f.lastCT != "application/json" {
				t.Errorf("headers: auth=%q ct=%q", f.lastAuth, f.lastCT)
			}
			var got map[string]any
			if err := json.Unmarshal(f.lastBody, &got); err != nil {
				t.Fatalf("body: %v", err)
			}
			want := map[string]any{
				"ShortCode":       "600000",
				"ResponseType":    "Completed",
				"ConfirmationURL": "https://x.example/hooks/c2b/t/confirmation",
				"ValidationURL":   "https://x.example/hooks/c2b/t/validation",
			}
			if len(got) != len(want) {
				t.Errorf("body keys = %v", got)
			}
			for k, v := range want {
				if got[k] != v {
					t.Errorf("body[%s] = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

func TestSimulate(t *testing.T) {
	f, c := newFake(t, 200, `{"ResponseCode":"0","ResponseDescription":"Accept the service request successfully."}`)
	resp, err := c.Simulate(context.Background(), testAccessToken, NewSimulateRequest("600000", 10, "", "Chama"))
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if resp.ResponseCode != "0" {
		t.Errorf("resp = %+v", resp)
	}
	if f.lastPath != "/mpesa/c2b/v1/simulate" || f.lastAuth != "Bearer "+testAccessToken {
		t.Errorf("request = %s auth=%q", f.lastPath, f.lastAuth)
	}
	want := `{"ShortCode":"600000","CommandID":"CustomerBuyGoodsOnline","Amount":10,"Msisdn":"254708374149","BillRefNumber":"Chama"}`
	if string(f.lastBody) != want {
		t.Errorf("body = %s\nwant   %s", f.lastBody, want)
	}

	f.status, f.body = 400, `{"errorCode":"400.002.02","errorMessage":"Bad Request - Invalid Amount"}`
	_, err = c.Simulate(context.Background(), testAccessToken, NewSimulateRequest("600000", 10, "254700000000", "x"))
	if err == nil || !strings.Contains(err.Error(), "Invalid Amount") {
		t.Fatalf("err = %v", err)
	}
}

func TestClientTransportErrorHasNoSecrets(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	c := NewClient(url, testKey, testSecret, nil)
	_, err := c.Token(context.Background())
	if err == nil {
		t.Fatal("want error")
	}
	assertNoSecrets(t, err.Error())
}

func TestNewClientDefaultTimeout(t *testing.T) {
	c := NewClient(SandboxBaseURL, testKey, testSecret, nil)
	if c.http.Timeout != DefaultTimeout || DefaultTimeout.Seconds() != 15 {
		t.Errorf("timeout = %v", c.http.Timeout)
	}
}

func TestBaseURLFor(t *testing.T) {
	tests := []struct {
		env     string
		want    string
		wantErr bool
	}{
		{"sandbox", SandboxBaseURL, false},
		{"production", ProductionBaseURL, false},
		{"", "", true},
		{"Production", "", true},
	}
	for _, tt := range tests {
		got, err := BaseURLFor(tt.env)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("BaseURLFor(%q) = %q, %v", tt.env, got, err)
		}
	}
}

func TestCallbackURLs(t *testing.T) {
	tests := []struct {
		name        string
		base        string
		token       string
		wantConfirm string
		wantValid   string
		wantErr     string
	}{
		{
			name: "ok", base: "https://chama.example.app", token: testPathToken,
			wantConfirm: "https://chama.example.app/hooks/c2b/" + testPathToken + "/confirmation",
			wantValid:   "https://chama.example.app/hooks/c2b/" + testPathToken + "/validation",
		},
		{
			name: "trailing slash", base: "https://chama.example.app/", token: "abcd",
			wantConfirm: "https://chama.example.app/hooks/c2b/abcd/confirmation",
			wantValid:   "https://chama.example.app/hooks/c2b/abcd/validation",
		},
		{name: "http rejected", base: "http://chama.example.app", token: "abcd", wantErr: "https"},
		{name: "no scheme", base: "chama.example.app", token: "abcd", wantErr: "https"},
		{name: "empty", base: "", token: "abcd", wantErr: "https"},
		{name: "query rejected", base: "https://chama.example.app/?a=b", token: "abcd", wantErr: "query or fragment"},
		{name: "empty token", base: "https://chama.example.app", token: "", wantErr: "path token"},
		{name: "slash in token", base: "https://chama.example.app", token: "a/b", wantErr: "path token"},
		{name: "mpesa host", base: "https://my-MPESA-hooks.example.app", token: "abcd", wantErr: `"mpesa"`},
		{name: "safaricom path", base: "https://x.example.app/Safaricom", token: "abcd", wantErr: `"safaricom"`},
		{name: "exe", base: "https://exe.example.app", token: "abcd", wantErr: `"exe"`},
		{name: "cmd", base: "https://x.example.app/CMD", token: "abcd", wantErr: `"cmd"`},
		{name: "sql", base: "https://mysql.example.app", token: "abcd", wantErr: `"sql"`},
		{name: "query word", base: "https://x.example.app/Query", token: "abcd", wantErr: `"query"`},
		{name: "banned word in token", base: "https://x.example.app", token: "execute", wantErr: `"exe"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, v, err := CallbackURLs(tt.base, tt.token)
			if tt.wantErr != "" {
				if !errors.Is(err, ErrBadCallbackURL) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if tt.token != "" && strings.Contains(err.Error(), tt.token) {
					t.Errorf("error leaks token: %v", err)
				}
				return
			}
			if err != nil || c != tt.wantConfirm || v != tt.wantValid {
				t.Fatalf("got %q %q %v", c, v, err)
			}
		})
	}
}

func TestRedactToken(t *testing.T) {
	s := "https://x/hooks/c2b/" + testPathToken + "/confirmation"
	got := RedactToken(s, testPathToken)
	if got != "https://x/hooks/c2b/0123.../confirmation" {
		t.Errorf("got %q", got)
	}
	if RedactToken("abc", "") != "abc" || RedactToken("ab", "ab") != "ab..." {
		t.Error("edge cases")
	}
}
