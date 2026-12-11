package daraja

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"unicode/utf8"
)

func TestStorageSafeJSON(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		wantChanged bool
		want        string // expected output; empty means same as raw
	}{
		{name: "clean body unchanged", raw: `{"FirstName":"JOHN","n":1.50}`},
		{name: "valid surrogate pair unchanged", raw: `{"FirstName":"\ud83d\ude00"}`},
		{name: "escaped backslash before u0000 unchanged", raw: `{"FirstName":"A\\u0000B"}`},
		{name: "other escapes unchanged", raw: `{"FirstName":"a\"b\n\u00e9"}`},
		{name: "NUL escape stripped", raw: `{"FirstName":"JO\u0000HN"}`, wantChanged: true, want: `{"FirstName":"JOHN"}`},
		{name: "NUL in key stripped", raw: `{"Fir\u0000st":"A"}`, wantChanged: true, want: `{"First":"A"}`},
		{name: "lone high surrogate", raw: `{"LastName":"A\ud800B"}`, wantChanged: true, want: "{\"LastName\":\"A\uFFFDB\"}"},
		{name: "lone high surrogate at end", raw: `{"LastName":"A\uD800"}`, wantChanged: true, want: "{\"LastName\":\"A\uFFFD\"}"},
		{name: "high followed by non-low", raw: `{"LastName":"\ud800\u0041"}`, wantChanged: true, want: "{\"LastName\":\"\uFFFDA\"}"},
		{name: "lone low surrogate", raw: `{"LastName":"\udc00"}`, wantChanged: true, want: "{\"LastName\":\"\uFFFD\"}"},
		{name: "invalid UTF-8 byte", raw: "{\"MiddleName\":\"MU\xffX\"}", wantChanged: true, want: "{\"MiddleName\":\"MU\uFFFDX\"}"},
		{
			name:        "nested values and numbers preserved",
			raw:         `{"a":["x\u0000",{"b":"\udfff"}],"n":1.50,"t":true,"z":null,"h":"<&>"}`,
			wantChanged: true,
			want:        "{\"a\":[\"x\",{\"b\":\"\uFFFD\"}],\"h\":\"<&>\",\"n\":1.50,\"t\":true,\"z\":null}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed, err := StorageSafeJSON([]byte(tt.raw))
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if changed != tt.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tt.wantChanged)
			}
			want := tt.want
			if want == "" {
				want = tt.raw
			}
			if string(got) != want {
				t.Errorf("out = %q, want %q", got, want)
			}
			assertJSONBSafe(t, got)
		})
	}
}

func TestStorageSafeJSONMalformed(t *testing.T) {
	_, _, err := StorageSafeJSON([]byte("{\"a\":\"\xff"))
	if !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("err = %v, want ErrInvalidPayload", err)
	}
}

func TestStorageSafeJSONRejects(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "top-level key collision", raw: `{"TransAmount":"1","TransAmount\u0000":"1000"}`},
		{name: "nested key collision", raw: `{"a":[{"b":"1","\u0000b":"2"}]}`},
		{name: "trailing value", raw: `{"a":"\u0000"} {"b":1}`},
		{name: "trailing garbage", raw: `{"a":"\u0000"}x`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Repeat so a map-order-dependent result would show up.
			for i := 0; i < 20; i++ {
				out, changed, err := StorageSafeJSON([]byte(tt.raw))
				if !errors.Is(err, ErrInvalidPayload) {
					t.Fatalf("err = %v, want ErrInvalidPayload", err)
				}
				if out != nil || changed {
					t.Fatalf("out = %q changed = %v, want nil false", out, changed)
				}
			}
		})
	}
}

func TestStorageSafeJSONTrailingWhitespaceAllowed(t *testing.T) {
	got, changed, err := StorageSafeJSON([]byte("{\"a\":\"x\\u0000\"} \n"))
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if !changed || string(got) != `{"a":"x"}` {
		t.Fatalf("out = %q changed = %v", got, changed)
	}
}

func TestStorageSafeJSONFixtures(t *testing.T) {
	for _, name := range []string{"nul_first_name.json", "lone_surrogate.json", "invalid_utf8_name.json"} {
		t.Run(name, func(t *testing.T) {
			raw, err := io.ReadAll(openFixture(t, name))
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			got, changed, err := StorageSafeJSON(raw)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if !changed {
				t.Error("changed = false, want true")
			}
			assertJSONBSafe(t, got)
		})
	}
}

func TestCleanText(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{name: "plain", in: "JOHN", want: "JOHN"},
		{name: "empty", in: "", want: ""},
		{name: "NUL stripped", in: "JO\x00HN\x00", want: "JOHN"},
		{name: "invalid UTF-8 replaced", in: "MU\xff\xfe", want: "MU\uFFFD"},
		{name: "valid multibyte kept", in: "Zoë", want: "Zoë"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CleanText(tt.in); got != tt.want {
				t.Errorf("CleanText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// assertJSONBSafe checks b is valid JSON, valid UTF-8 and free of escapes
// Postgres jsonb rejects.
func assertJSONBSafe(t *testing.T, b []byte) {
	t.Helper()
	if !json.Valid(b) {
		t.Errorf("not valid JSON: %q", b)
	}
	if !utf8.Valid(b) {
		t.Errorf("not valid UTF-8: %q", b)
	}
	if hasUnsafeEscape(b) || bytes.Contains(b, []byte{0}) {
		t.Errorf("contains NUL or lone surrogate: %q", b)
	}
}
