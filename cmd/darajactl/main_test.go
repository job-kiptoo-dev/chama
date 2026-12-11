package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Obviously fake values.
const (
	testPathToken   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testKey         = "fake-consumer-key"
	testSecret      = "fake-consumer-secret"
	testAccessToken = "fake-access-token"
)

func baseEnv(darajaEnv string) map[string]string {
	return map[string]string{
		"CALLBACK_PATH_TOKEN":    testPathToken,
		"DARAJA_SHORTCODE":       "600000",
		"DARAJA_ENV":             darajaEnv,
		"DARAJA_CONSUMER_KEY":    testKey,
		"DARAJA_CONSUMER_SECRET": testSecret,
		"PUBLIC_BASE_URL":        "https://chama.example.app/",
	}
}

type call struct {
	method, path string
	body         []byte
}

// fakeDaraja serves OAuth plus one canned API response and records calls.
type fakeDaraja struct {
	mu        sync.Mutex
	calls     []call
	apiStatus int
	apiBody   string
}

func (f *fakeDaraja) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.calls = append(f.calls, call{r.Method, r.URL.Path, b})
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/oauth/v1/generate" {
		if u, p, ok := r.BasicAuth(); !ok || u != testKey || p != testSecret {
			w.WriteHeader(http.StatusBadRequest)
			if _, err := io.WriteString(w, `{"errorCode":"400.008.01","errorMessage":"Invalid Authentication passed"}`); err != nil {
				panic(err)
			}
			return
		}
		if _, err := io.WriteString(w, `{"access_token":"`+testAccessToken+`","expires_in":"3599"}`); err != nil {
			panic(err)
		}
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+testAccessToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(f.apiStatus)
	if _, err := io.WriteString(w, f.apiBody); err != nil {
		panic(err)
	}
}

type harness struct {
	fake   *fakeDaraja
	stdout *bytes.Buffer
	env    env
	gotEnv string
}

func newHarness(t *testing.T, vars map[string]string) *harness {
	t.Helper()
	h := &harness{
		fake:   &fakeDaraja{apiStatus: 200, apiBody: `{"ResponseCode":"0","ResponseDescription":"Success"}`},
		stdout: &bytes.Buffer{},
	}
	srv := httptest.NewServer(h.fake)
	t.Cleanup(srv.Close)
	h.env = env{
		lookup:     func(k string) string { return vars[k] },
		stdout:     h.stdout,
		stderr:     io.Discard,
		httpClient: srv.Client(),
		baseURL: func(e string) (string, error) {
			h.gotEnv = e
			return srv.URL, nil
		},
	}
	return h
}

func TestRegisterURL(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		vars      map[string]string
		apiStatus int
		apiBody   string
		wantPath  string
		wantErr   string
		wantUsage bool
	}{
		{name: "default v2", args: nil, vars: baseEnv(""), wantPath: "/mpesa/c2b/v2/registerurl"},
		{name: "v1", args: []string{"-api-version", "v1"}, vars: baseEnv("production"), wantPath: "/mpesa/c2b/v1/registerurl"},
		{name: "bad version", args: []string{"-api-version", "v3"}, vars: baseEnv(""), wantErr: "v2 or v1", wantUsage: true},
		{name: "unknown flag", args: []string{"-nope"}, vars: baseEnv(""), wantErr: "nope", wantUsage: true},
		{name: "extra arg", args: []string{"extra"}, vars: baseEnv(""), wantErr: "unexpected", wantUsage: true},
		{
			name: "missing creds", vars: map[string]string{"CALLBACK_PATH_TOKEN": testPathToken, "DARAJA_SHORTCODE": "1", "PUBLIC_BASE_URL": "https://x.example"},
			wantErr: "DARAJA_CONSUMER_KEY",
		},
		{
			name: "http base url", vars: func() map[string]string { m := baseEnv(""); m["PUBLIC_BASE_URL"] = "http://x.example"; return m }(),
			wantErr: "PUBLIC_BASE_URL",
		},
		{
			name: "banned word", vars: func() map[string]string {
				m := baseEnv("")
				m["PUBLIC_BASE_URL"] = "https://mpesa-chama.example"
				return m
			}(),
			wantErr: `banned word "mpesa"`,
		},
		{
			name: "daraja error v2 hints v1", vars: baseEnv(""), apiStatus: 400,
			apiBody:  `{"errorCode":"400.003.02","errorMessage":"Bad Request - Invalid ShortCode"}`,
			wantPath: "/mpesa/c2b/v2/registerurl",
			wantErr:  "Invalid ShortCode (if v2 is not enabled",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, tt.vars)
			if tt.apiStatus != 0 {
				h.fake.apiStatus, h.fake.apiBody = tt.apiStatus, tt.apiBody
			}
			err := run(context.Background(), append([]string{"register-url"}, tt.args...), h.env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if errors.Is(err, errUsage) != tt.wantUsage {
					t.Errorf("usage error = %v, want %v", !tt.wantUsage, tt.wantUsage)
				}
				for _, s := range []string{testPathToken, testSecret, testAccessToken} {
					if strings.Contains(err.Error(), s) {
						t.Errorf("error leaks a secret: %v", err)
					}
				}
				if tt.wantPath == "" && len(h.fake.calls) != 0 {
					t.Errorf("unexpected Daraja calls: %d", len(h.fake.calls))
				}
				return
			}
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if len(h.fake.calls) != 2 || h.fake.calls[0].path != "/oauth/v1/generate" || h.fake.calls[1].path != tt.wantPath {
				t.Fatalf("calls = %+v", h.fake.calls)
			}
			var body map[string]string
			if err := json.Unmarshal(h.fake.calls[1].body, &body); err != nil {
				t.Fatalf("body: %v", err)
			}
			wantPrefix := "https://chama.example.app/hooks/c2b/" + testPathToken
			if body["ConfirmationURL"] != wantPrefix+"/confirmation" || body["ValidationURL"] != wantPrefix+"/validation" ||
				body["ShortCode"] != "600000" || body["ResponseType"] != "Completed" {
				t.Errorf("body = %v", body)
			}
			if !strings.Contains(h.stdout.String(), "ok") {
				t.Errorf("stdout = %q", h.stdout.String())
			}
		})
	}
}

func TestRegisterURLDryRun(t *testing.T) {
	h := newHarness(t, baseEnv("production"))
	if err := run(context.Background(), []string{"register-url", "-dry-run"}, h.env); err != nil {
		t.Fatalf("run: %v", err)
	}
	out := h.stdout.String()
	if len(h.fake.calls) != 0 {
		t.Errorf("dry run called Daraja %d times", len(h.fake.calls))
	}
	if strings.Contains(out, testPathToken) || strings.Contains(out, testSecret) || strings.Contains(out, testKey) {
		t.Errorf("dry run leaks a secret: %s", out)
	}
	for _, want := range []string{
		"DARAJA_ENV=production",
		"/mpesa/c2b/v2/registerurl",
		"https://chama.example.app/hooks/c2b/0123.../confirmation",
		"https://chama.example.app/hooks/c2b/0123.../validation",
		`"ResponseType": "Completed"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output missing %q:\n%s", want, out)
		}
	}
	if h.gotEnv != "production" {
		t.Errorf("base URL env = %q", h.gotEnv)
	}
}

func TestSimulate(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		darajaEnv  string
		wantErr    error
		wantErrStr string
		wantBody   string
	}{
		{
			name: "sandbox default msisdn", args: []string{"-amount", "10", "-ref", "Chama"}, darajaEnv: "sandbox",
			wantBody: `{"ShortCode":"600000","CommandID":"CustomerBuyGoodsOnline","Amount":10,"Msisdn":"254708374149","BillRefNumber":"Chama"}`,
		},
		{
			name: "empty env defaults to sandbox", args: []string{"-amount", "5", "-ref", "x", "-msisdn", "254700000001"}, darajaEnv: "",
			wantBody: `{"ShortCode":"600000","CommandID":"CustomerBuyGoodsOnline","Amount":5,"Msisdn":"254700000001","BillRefNumber":"x"}`,
		},
		{name: "production refused", args: []string{"-amount", "10", "-ref", "x"}, darajaEnv: "production", wantErr: ErrNotSandbox},
		{name: "invalid env", args: []string{"-amount", "10", "-ref", "x"}, darajaEnv: "staging", wantErrStr: "DARAJA_ENV"},
		{name: "zero amount", args: []string{"-amount", "0", "-ref", "x"}, darajaEnv: "sandbox", wantErr: errUsage},
		{name: "missing ref", args: []string{"-amount", "1"}, darajaEnv: "sandbox", wantErr: errUsage},
		{name: "bad msisdn", args: []string{"-amount", "1", "-ref", "x", "-msisdn", "0712"}, darajaEnv: "sandbox", wantErr: errUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, baseEnv(tt.darajaEnv))
			err := run(context.Background(), append([]string{"simulate"}, tt.args...), h.env)
			if tt.wantErr != nil || tt.wantErrStr != "" {
				if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) || !strings.Contains(err.Error(), tt.wantErrStr) {
					t.Fatalf("err = %v, want %v %q", err, tt.wantErr, tt.wantErrStr)
				}
				if len(h.fake.calls) != 0 {
					t.Errorf("refused simulate still called Daraja %d times", len(h.fake.calls))
				}
				return
			}
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if len(h.fake.calls) != 2 || h.fake.calls[1].path != "/mpesa/c2b/v1/simulate" {
				t.Fatalf("calls = %+v", h.fake.calls)
			}
			if string(h.fake.calls[1].body) != tt.wantBody {
				t.Errorf("body = %s\nwant   %s", h.fake.calls[1].body, tt.wantBody)
			}
			if h.gotEnv != "sandbox" {
				t.Errorf("base URL env = %q", h.gotEnv)
			}
		})
	}
}

func TestRunSubcommands(t *testing.T) {
	h := newHarness(t, baseEnv(""))
	if err := run(context.Background(), nil, h.env); !errors.Is(err, errUsage) {
		t.Errorf("no args: %v", err)
	}
	if err := run(context.Background(), []string{"bogus"}, h.env); !errors.Is(err, errUsage) {
		t.Errorf("bogus: %v", err)
	}
	if err := run(context.Background(), []string{"help"}, h.env); err != nil || !strings.Contains(h.stdout.String(), "register-url") {
		t.Errorf("help: %v %q", err, h.stdout.String())
	}
}
