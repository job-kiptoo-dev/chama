package ui

import "testing"

func TestSettingsConfigured(t *testing.T) {
	tests := []struct {
		name, baseURL, token string
		want                 bool
	}{
		{"empty URL", "", "tok", false},
		{"empty token", DefaultBaseURL, "", false},
		{"default URL", DefaultBaseURL, "tok", true},
		{"padded default URL", "  " + DefaultBaseURL + "\t", "tok", true},
		{"legacy placeholder", legacyPlaceholderBaseURL, "tok", false},
		{"legacy placeholder trailing slash", legacyPlaceholderBaseURL + "/", "tok", false},
		{"legacy placeholder upper case", "HTTPS://YOUR-VERCEL-DOMAIN.VERCEL.APP", "tok", false},
		{"other server", "https://other.example.com", "tok", true},
		{"whitespace token", DefaultBaseURL, " \t\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := settingsConfigured(tt.baseURL, tt.token); got != tt.want {
				t.Errorf("settingsConfigured(%q, %q) = %v, want %v", tt.baseURL, tt.token, got, tt.want)
			}
		})
	}
}
