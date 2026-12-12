// Package config loads and validates configuration from environment
// variables. Lookups are injectable so tests never touch the real
// environment. Error messages name offending variables but never include
// their values.
package config

import (
	"net/url"
	"regexp"
	"strings"
)

// Env var names.
const (
	VarDatabaseURL              = "DATABASE_URL"
	VarCallbackPathToken        = "CALLBACK_PATH_TOKEN"
	VarAppAPIToken              = "APP_API_TOKEN"
	VarDarajaShortcode          = "DARAJA_SHORTCODE"
	VarDarajaCallbackShortcodes = "DARAJA_CALLBACK_SHORTCODES"
	VarDarajaEnv                = "DARAJA_ENV"
	VarDarajaConsumerKey        = "DARAJA_CONSUMER_KEY"
	VarDarajaConsumerSecret     = "DARAJA_CONSUMER_SECRET"
	VarPublicBaseURL            = "PUBLIC_BASE_URL"
)

// Daraja environments.
const (
	EnvSandbox    = "sandbox"
	EnvProduction = "production"
)

// MinAppAPITokenLen is the minimum length of APP_API_TOKEN.
const MinAppAPITokenLen = 32

var (
	callbackTokenRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	digitsRe        = regexp.MustCompile(`^[0-9]+$`)
)

// Lookup returns the value of an env var, or "" if unset.
type Lookup func(string) string

// Callbacks is the configuration for the Daraja callback handlers.
type Callbacks struct {
	DatabaseURL       string
	CallbackPathToken string
	// AllowedShortcodes are the shortcodes accepted in callbacks.
	AllowedShortcodes []string
}

// Read is the configuration for the read API and the registry API.
type Read struct {
	DatabaseURL string
	AppAPIToken string
	// ChamaShortcode is the till short code recorded on the chama. It is ""
	// when neither DARAJA_SHORTCODE nor DARAJA_CALLBACK_SHORTCODES is set;
	// the registry API then refuses to set up the chama.
	ChamaShortcode string
}

// CLI is the configuration for the darajactl CLI.
type CLI struct {
	CallbackPathToken string
	Shortcode         string
	DarajaEnv         string
	ConsumerKey       string
	ConsumerSecret    string
	PublicBaseURL     string
}

// collector accumulates validation problems by variable name.
type collector struct {
	lookup Lookup
	issues []Issue
}

func (c *collector) get(name string) string {
	return strings.TrimSpace(c.lookup(name))
}

func (c *collector) fail(name, rule string) {
	c.issues = append(c.issues, Issue{Var: name, Rule: rule})
}

func (c *collector) err() error {
	if len(c.issues) == 0 {
		return nil
	}
	return &Error{Issues: c.issues}
}

func (c *collector) required(name string) string {
	v := c.get(name)
	if v == "" {
		c.fail(name, "required")
	}
	return v
}

func (c *collector) callbackToken() string {
	v := c.get(VarCallbackPathToken)
	if !callbackTokenRe.MatchString(v) {
		c.fail(VarCallbackPathToken, "must be 64 lowercase hex characters")
	}
	return v
}

func (c *collector) shortcode() string {
	v := c.get(VarDarajaShortcode)
	if !digitsRe.MatchString(v) {
		c.fail(VarDarajaShortcode, "required, digits only")
	}
	return v
}

func newCollector(lookup Lookup) *collector {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	return &collector{lookup: lookup}
}

// LoadCallbacks loads configuration for the callback handlers.
// DARAJA_CALLBACK_SHORTCODES, when set, is the allow-list; otherwise
// DARAJA_SHORTCODE is used and is then required.
func LoadCallbacks(lookup Lookup) (Callbacks, error) {
	c := newCollector(lookup)
	cfg := Callbacks{
		DatabaseURL:       c.required(VarDatabaseURL),
		CallbackPathToken: c.callbackToken(),
	}

	if list := c.get(VarDarajaCallbackShortcodes); list != "" {
		codes, ok := parseShortcodeList(list)
		if !ok {
			c.fail(VarDarajaCallbackShortcodes, "must be a comma-separated list of digit-only shortcodes")
		}
		cfg.AllowedShortcodes = codes
		// DARAJA_SHORTCODE is optional here, but must be valid if set.
		if sc := c.get(VarDarajaShortcode); sc != "" && !digitsRe.MatchString(sc) {
			c.fail(VarDarajaShortcode, "digits only")
		}
	} else {
		sc := c.shortcode()
		cfg.AllowedShortcodes = []string{sc}
	}

	if err := c.err(); err != nil {
		return Callbacks{}, err
	}
	return cfg, nil
}

// LoadRead loads configuration for the read API.
func LoadRead(lookup Lookup) (Read, error) {
	c := newCollector(lookup)
	cfg := Read{
		DatabaseURL: c.required(VarDatabaseURL),
		AppAPIToken: c.get(VarAppAPIToken),
	}
	if len(cfg.AppAPIToken) < MinAppAPITokenLen {
		c.fail(VarAppAPIToken, "must be at least 32 characters")
	}
	cfg.ChamaShortcode = c.chamaShortcode()
	if err := c.err(); err != nil {
		return Read{}, err
	}
	return cfg, nil
}

// chamaShortcode returns DARAJA_SHORTCODE, else the first entry of
// DARAJA_CALLBACK_SHORTCODES, else "" (not an error). A set but invalid
// variable is an issue.
func (c *collector) chamaShortcode() string {
	if sc := c.get(VarDarajaShortcode); sc != "" {
		if !digitsRe.MatchString(sc) {
			c.fail(VarDarajaShortcode, "digits only")
			return ""
		}
		return sc
	}
	if list := c.get(VarDarajaCallbackShortcodes); list != "" {
		codes, ok := parseShortcodeList(list)
		if !ok {
			c.fail(VarDarajaCallbackShortcodes, "must be a comma-separated list of digit-only shortcodes")
			return ""
		}
		return codes[0]
	}
	return ""
}

// LoadCLI loads configuration for darajactl.
func LoadCLI(lookup Lookup) (CLI, error) {
	c := newCollector(lookup)
	cfg := CLI{
		CallbackPathToken: c.callbackToken(),
		Shortcode:         c.shortcode(),
		DarajaEnv:         c.get(VarDarajaEnv),
		ConsumerKey:       c.required(VarDarajaConsumerKey),
		ConsumerSecret:    c.required(VarDarajaConsumerSecret),
		PublicBaseURL:     c.get(VarPublicBaseURL),
	}
	switch cfg.DarajaEnv {
	case "":
		cfg.DarajaEnv = EnvSandbox
	case EnvSandbox, EnvProduction:
	default:
		c.fail(VarDarajaEnv, "must be sandbox or production")
	}
	if !isHTTPSURL(cfg.PublicBaseURL) {
		c.fail(VarPublicBaseURL, "must be an https:// URL")
	}
	if err := c.err(); err != nil {
		return CLI{}, err
	}
	cfg.PublicBaseURL = strings.TrimRight(cfg.PublicBaseURL, "/")
	return cfg, nil
}

func parseShortcodeList(list string) ([]string, bool) {
	parts := strings.Split(list, ",")
	codes := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if !digitsRe.MatchString(p) {
			return nil, false
		}
		codes = append(codes, p)
	}
	return codes, true
}

func isHTTPSURL(raw string) bool {
	if !strings.HasPrefix(raw, "https://") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Host != ""
}
