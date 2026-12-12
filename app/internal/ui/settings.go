package ui

import "strings"

// legacyPlaceholderBaseURL is the DefaultBaseURL shipped in version 1.0.0.
// A device may still have it saved in preferences; it never points at a
// real server, so it counts as not configured.
const legacyPlaceholderBaseURL = "https://YOUR-VERCEL-DOMAIN.vercel.app"

// settingsConfigured reports whether a server address and token are set.
// Surrounding whitespace is ignored, and the 1.0.0 placeholder address
// (with or without a trailing slash, in any case) is treated as unset.
func settingsConfigured(baseURL, token string) bool {
	baseURL, token = strings.TrimSpace(baseURL), strings.TrimSpace(token)
	if baseURL == "" || token == "" {
		return false
	}
	return !strings.EqualFold(strings.TrimRight(baseURL, "/"), legacyPlaceholderBaseURL)
}
