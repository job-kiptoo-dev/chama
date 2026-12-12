package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Obviously fake test values.
const (
	testDBURL   = "postgres://u:p@localhost:6543/db"
	testCBToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testAPITok  = "test-app-token-aaaaaaaaaaaaaaaaaaaaaaaa"
)

func mapLookup(m map[string]string) Lookup {
	return func(k string) string { return m[k] }
}

func errVars(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		return nil
	}
	var ce *Error
	if !errors.As(err, &ce) {
		t.Fatalf("error is %T, want *config.Error", err)
	}
	return ce.Vars()
}

func TestLoadCallbacks(t *testing.T) {
	base := func() map[string]string {
		return map[string]string{
			VarDatabaseURL:       testDBURL,
			VarCallbackPathToken: testCBToken,
			VarDarajaShortcode:   "600000",
		}
	}
	tests := []struct {
		name        string
		mutate      func(m map[string]string)
		wantVars    []string
		wantAllowed []string
	}{
		{name: "valid default allow-list", mutate: func(map[string]string) {}, wantAllowed: []string{"600000"}},
		{
			name: "explicit allow-list",
			mutate: func(m map[string]string) {
				m[VarDarajaCallbackShortcodes] = " 600000, 174379 "
			},
			wantAllowed: []string{"600000", "174379"},
		},
		{
			name: "allow-list without shortcode",
			mutate: func(m map[string]string) {
				delete(m, VarDarajaShortcode)
				m[VarDarajaCallbackShortcodes] = "174379"
			},
			wantAllowed: []string{"174379"},
		},
		{
			name:     "bad allow-list",
			mutate:   func(m map[string]string) { m[VarDarajaCallbackShortcodes] = "600000,abc" },
			wantVars: []string{VarDarajaCallbackShortcodes},
		},
		{
			name:     "empty item in allow-list",
			mutate:   func(m map[string]string) { m[VarDarajaCallbackShortcodes] = "600000,," },
			wantVars: []string{VarDarajaCallbackShortcodes},
		},
		{
			name: "all missing",
			mutate: func(m map[string]string) {
				for k := range m {
					delete(m, k)
				}
			},
			wantVars: []string{VarDatabaseURL, VarCallbackPathToken, VarDarajaShortcode},
		},
		{
			name:     "uppercase hex token rejected",
			mutate:   func(m map[string]string) { m[VarCallbackPathToken] = strings.ToUpper(testCBToken) },
			wantVars: []string{VarCallbackPathToken},
		},
		{
			name:     "short token rejected",
			mutate:   func(m map[string]string) { m[VarCallbackPathToken] = testCBToken[:63] },
			wantVars: []string{VarCallbackPathToken},
		},
		{
			name:     "non-digit shortcode",
			mutate:   func(m map[string]string) { m[VarDarajaShortcode] = "60a000" },
			wantVars: []string{VarDarajaShortcode},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := base()
			tt.mutate(m)
			cfg, err := LoadCallbacks(mapLookup(m))
			if got := errVars(t, err); !reflect.DeepEqual(got, tt.wantVars) {
				t.Fatalf("error vars = %v, want %v (err=%v)", got, tt.wantVars, err)
			}
			if err != nil {
				return
			}
			if !reflect.DeepEqual(cfg.AllowedShortcodes, tt.wantAllowed) {
				t.Errorf("AllowedShortcodes = %v, want %v", cfg.AllowedShortcodes, tt.wantAllowed)
			}
			if cfg.DatabaseURL != testDBURL || cfg.CallbackPathToken != testCBToken {
				t.Errorf("unexpected cfg %+v", cfg)
			}
		})
	}
}

func TestLoadRead(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		wantVars []string
	}{
		{name: "valid", env: map[string]string{VarDatabaseURL: testDBURL, VarAppAPIToken: testAPITok}},
		{name: "missing all", env: map[string]string{}, wantVars: []string{VarDatabaseURL, VarAppAPIToken}},
		{
			name:     "short token",
			env:      map[string]string{VarDatabaseURL: testDBURL, VarAppAPIToken: strings.Repeat("x", 31)},
			wantVars: []string{VarAppAPIToken},
		},
		{
			name:     "blank database url",
			env:      map[string]string{VarDatabaseURL: "   ", VarAppAPIToken: testAPITok},
			wantVars: []string{VarDatabaseURL},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := LoadRead(mapLookup(tt.env))
			if got := errVars(t, err); !reflect.DeepEqual(got, tt.wantVars) {
				t.Fatalf("error vars = %v, want %v (err=%v)", got, tt.wantVars, err)
			}
			if err == nil && (cfg.AppAPIToken != testAPITok || cfg.DatabaseURL != testDBURL) {
				t.Errorf("unexpected cfg")
			}
		})
	}
}

func TestLoadCLI(t *testing.T) {
	base := func() map[string]string {
		return map[string]string{
			VarCallbackPathToken:    testCBToken,
			VarDarajaShortcode:      "600000",
			VarDarajaConsumerKey:    "test-key",
			VarDarajaConsumerSecret: "test-secret",
			VarPublicBaseURL:        "https://example.test/",
		}
	}
	tests := []struct {
		name     string
		mutate   func(m map[string]string)
		wantVars []string
		wantEnv  string
	}{
		{name: "defaults to sandbox", mutate: func(map[string]string) {}, wantEnv: EnvSandbox},
		{name: "production", mutate: func(m map[string]string) { m[VarDarajaEnv] = EnvProduction }, wantEnv: EnvProduction},
		{name: "bad env", mutate: func(m map[string]string) { m[VarDarajaEnv] = "staging" }, wantVars: []string{VarDarajaEnv}},
		{name: "http base url", mutate: func(m map[string]string) { m[VarPublicBaseURL] = "http://example.test" }, wantVars: []string{VarPublicBaseURL}},
		{name: "https without host", mutate: func(m map[string]string) { m[VarPublicBaseURL] = "https://" }, wantVars: []string{VarPublicBaseURL}},
		{
			name: "missing credentials",
			mutate: func(m map[string]string) {
				delete(m, VarDarajaConsumerKey)
				delete(m, VarDarajaConsumerSecret)
			},
			wantVars: []string{VarDarajaConsumerKey, VarDarajaConsumerSecret},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := base()
			tt.mutate(m)
			cfg, err := LoadCLI(mapLookup(m))
			if got := errVars(t, err); !reflect.DeepEqual(got, tt.wantVars) {
				t.Fatalf("error vars = %v, want %v (err=%v)", got, tt.wantVars, err)
			}
			if err != nil {
				return
			}
			if cfg.DarajaEnv != tt.wantEnv {
				t.Errorf("DarajaEnv = %q, want %q", cfg.DarajaEnv, tt.wantEnv)
			}
			if cfg.PublicBaseURL != "https://example.test" {
				t.Errorf("PublicBaseURL = %q, want trailing slash trimmed", cfg.PublicBaseURL)
			}
		})
	}
}

func TestLoadReadChamaShortcode(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		want     string
		wantVars []string
	}{
		{name: "none set is not an error", env: map[string]string{}, want: ""},
		{name: "shortcode", env: map[string]string{VarDarajaShortcode: " 600000 "}, want: "600000"},
		{
			name: "shortcode wins over list",
			env:  map[string]string{VarDarajaShortcode: "600000", VarDarajaCallbackShortcodes: "174379,600000"},
			want: "600000",
		},
		{name: "first of list", env: map[string]string{VarDarajaCallbackShortcodes: " 174379 , 600000"}, want: "174379"},
		{name: "bad shortcode", env: map[string]string{VarDarajaShortcode: "60a000"}, wantVars: []string{VarDarajaShortcode}},
		{
			name:     "bad shortcode with good list",
			env:      map[string]string{VarDarajaShortcode: "60a000", VarDarajaCallbackShortcodes: "174379"},
			wantVars: []string{VarDarajaShortcode},
		},
		{name: "bad list", env: map[string]string{VarDarajaCallbackShortcodes: "174379,x"}, wantVars: []string{VarDarajaCallbackShortcodes}},
		{name: "empty list item", env: map[string]string{VarDarajaCallbackShortcodes: "174379,,"}, wantVars: []string{VarDarajaCallbackShortcodes}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{VarDatabaseURL: testDBURL, VarAppAPIToken: testAPITok}
			for k, v := range tt.env {
				env[k] = v
			}
			cfg, err := LoadRead(mapLookup(env))
			if got := errVars(t, err); !reflect.DeepEqual(got, tt.wantVars) {
				t.Fatalf("error vars = %v, want %v (err=%v)", got, tt.wantVars, err)
			}
			if err != nil {
				return
			}
			if cfg.ChamaShortcode != tt.want {
				t.Errorf("ChamaShortcode = %q, want %q", cfg.ChamaShortcode, tt.want)
			}
		})
	}
}

func TestLoadReadChamaShortcodeErrorsNeverContainValues(t *testing.T) {
	envs := []map[string]string{
		{VarDarajaShortcode: "l3akv4lue-shortcode"},
		{VarDarajaCallbackShortcodes: "1,l3akv4lue-list"},
	}
	for _, extra := range envs {
		env := map[string]string{VarDatabaseURL: testDBURL, VarAppAPIToken: testAPITok}
		for k, v := range extra {
			env[k] = v
		}
		_, err := LoadRead(mapLookup(env))
		if err == nil {
			t.Fatalf("expected error for %v", extra)
		}
		if strings.Contains(strings.ToLower(err.Error()), "l3akv4lue") {
			t.Fatalf("error message leaks a value: %q", err.Error())
		}
	}
}

func TestNilLookupReportsAllMissing(t *testing.T) {
	_, err := LoadRead(nil)
	if got := errVars(t, err); !reflect.DeepEqual(got, []string{VarDatabaseURL, VarAppAPIToken}) {
		t.Fatalf("vars = %v", got)
	}
}

// TestErrorsNeverContainValues feeds distinctive invalid values and asserts
// that none of them leak into the error message.
func TestErrorsNeverContainValues(t *testing.T) {
	secrets := map[string]string{
		VarDatabaseURL:              "", // missing
		VarCallbackPathToken:        "l3akv4lue-cbtoken-should-not-leak",
		VarAppAPIToken:              "l3akv4lue-short",
		VarDarajaShortcode:          "l3akv4lue-shortcode",
		VarDarajaCallbackShortcodes: "l3akv4lue-list,1",
		VarDarajaEnv:                "l3akv4lue-env",
		VarDarajaConsumerKey:        "",
		VarDarajaConsumerSecret:     "",
		VarPublicBaseURL:            "http://l3akv4lue-host.example",
	}
	loaders := map[string]func(Lookup) error{
		"callbacks": func(l Lookup) error { _, err := LoadCallbacks(l); return err },
		"read":      func(l Lookup) error { _, err := LoadRead(l); return err },
		"cli":       func(l Lookup) error { _, err := LoadCLI(l); return err },
	}
	for name, load := range loaders {
		t.Run(name, func(t *testing.T) {
			err := load(mapLookup(secrets))
			if err == nil {
				t.Fatal("expected error")
			}
			msg := err.Error()
			if strings.Contains(strings.ToLower(msg), "l3akv4lue") {
				t.Fatalf("error message leaks a value: %q", msg)
			}
			for _, v := range errVars(t, err) {
				if !strings.Contains(msg, v) {
					t.Errorf("message %q does not name %s", msg, v)
				}
			}
		})
	}
}
