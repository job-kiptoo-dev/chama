// Package client talks to the Chama API: the read API (GET /api/payments)
// and the chama/member registry API (registry.go).
//
// The DTOs here are copies of the server's pkg/httpapi contract; the
// contract tests decode the server's golden files strictly to keep them in
// sync.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"chama/app/internal/period"
)

const (
	// Timeout bounds every request made by a client built with NewClient.
	Timeout = 15 * time.Second

	paymentsPath = "/api/payments"
	// maxBodyBytes caps how much of a response is read. 5000 payments at
	// roughly 150 bytes each is well under this.
	maxBodyBytes = 8 << 20
	// maxErrorBytes caps how much of an error body is read.
	maxErrorBytes = 4 << 10
)

// Sentinel errors returned (possibly wrapped) by Fetch.
var (
	// ErrUnauthorized means the server rejected the token (HTTP 401).
	ErrUnauthorized = errors.New("unauthorized: the token was rejected")
	// ErrRangeTooLarge means the period holds too many payments (HTTP 422).
	ErrRangeTooLarge = errors.New("range too large; narrow the filter")
	// ErrBadRequest means the server rejected the query (HTTP 400). The
	// concrete error is a *BadRequestError carrying the server's message.
	ErrBadRequest = errors.New("bad request")
	// ErrInvalidConfig is wrapped by NewClient validation errors.
	ErrInvalidConfig = errors.New("invalid client settings")
)

// BadRequestError is returned for HTTP 400 and matches ErrBadRequest with
// errors.Is.
type BadRequestError struct {
	Message string
}

func (e *BadRequestError) Error() string { return "bad request: " + e.Message }

// Is reports whether target is ErrBadRequest.
func (e *BadRequestError) Is(target error) bool { return target == ErrBadRequest }

// StatusError is returned for any other unexpected HTTP status.
type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("server returned %d: %s", e.Code, e.Message)
}

// Report is the GET /api/payments response.
type Report struct {
	From       string       `json:"from"`
	To         string       `json:"to"`
	TotalCents int64        `json:"total_cents"`
	Count      int          `json:"count"`
	ByPayer    []PayerTotal `json:"by_payer"`
	Payments   []Payment    `json:"payments"`
	// UnmatchedTotalCents and UnmatchedCount cover payments that are
	// ambiguous or match no member; excluded payments are in neither.
	UnmatchedTotalCents int64         `json:"unmatched_total_cents"`
	UnmatchedCount      int           `json:"unmatched_count"`
	ByMember            []MemberTotal `json:"by_member"`
}

// MemberTotal is one entry of Report.ByMember. ExpectedCents and
// BalanceCents are nil when no monthly expectation applies.
type MemberTotal struct {
	MemberID      int64  `json:"member_id"`
	Name          string `json:"name"`
	Archived      bool   `json:"archived"`
	TotalCents    int64  `json:"total_cents"`
	Count         int    `json:"count"`
	ExpectedCents *int64 `json:"expected_cents"`
	BalanceCents  *int64 `json:"balance_cents"`
}

// PayerTotal is one entry of Report.ByPayer.
type PayerTotal struct {
	Name       string `json:"name"`
	TotalCents int64  `json:"total_cents"`
	Count      int    `json:"count"`
}

// Match statuses of Payment.Match.
const (
	MatchLinked    = "linked"
	MatchAuto      = "auto"
	MatchAmbiguous = "ambiguous"
	MatchUnmatched = "unmatched"
	MatchExcluded  = "excluded"
)

// Payment is one entry of Report.Payments. TransTime keeps the server's
// EAT offset. MemberID and MemberName are set only when Match is
// MatchLinked or MatchAuto.
type Payment struct {
	TransID     string    `json:"trans_id"`
	Name        string    `json:"name"`
	AmountCents int64     `json:"amount_cents"`
	TransTime   time.Time `json:"trans_time"`
	ShortCode   string    `json:"short_code"`
	MemberID    *int64    `json:"member_id"`
	MemberName  string    `json:"member_name"`
	Match       string    `json:"match"`
}

// Client fetches reports. Build it with NewClient so BaseURL is validated.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient validates baseURL and token. baseURL must be https, except
// http://localhost and http://127.0.0.1 for local development. A nil
// httpClient gets a default with a 15s timeout.
func NewClient(baseURL, token string, httpClient *http.Client) (*Client, error) {
	base, err := normalizeBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("%w: token is required", ErrInvalidConfig)
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return nil, fmt.Errorf("%w: token must not contain whitespace", ErrInvalidConfig)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: Timeout}
	}
	return &Client{BaseURL: base, Token: token, HTTP: httpClient}, nil
}

// String redacts the token so the client is safe to print.
func (c *Client) String() string {
	return fmt.Sprintf("client.Client{BaseURL: %q, Token: [redacted]}", c.BaseURL)
}

func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: server URL is required", ErrInvalidConfig)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: server URL is not a valid URL", ErrInvalidConfig)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: server URL must not contain credentials", ErrInvalidConfig)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: server URL must not contain a query or fragment", ErrInvalidConfig)
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("%w: server URL must include a host", ErrInvalidConfig)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" {
			return "", fmt.Errorf("%w: server URL must use https (http is only allowed for localhost)", ErrInvalidConfig)
		}
	default:
		return "", fmt.Errorf("%w: server URL must use https", ErrInvalidConfig)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// Fetch loads the report for p.
func (c *Client) Fetch(ctx context.Context, p period.Period) (Report, error) {
	endpoint := c.BaseURL + paymentsPath + "?" + p.Values().Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Report{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: Timeout}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return Report{}, fmt.Errorf("request payments: %w", err)
	}
	defer func() {
		// The body is fully handled below; a close error cannot change the
		// outcome, so it is intentionally dropped here.
		_ = resp.Body.Close()
	}()

	switch resp.StatusCode {
	case http.StatusOK:
		return decodeReport(io.LimitReader(resp.Body, maxBodyBytes))
	case http.StatusUnauthorized:
		return Report{}, ErrUnauthorized
	case http.StatusUnprocessableEntity:
		return Report{}, ErrRangeTooLarge
	case http.StatusBadRequest:
		return Report{}, &BadRequestError{Message: errorMessage(resp)}
	default:
		return Report{}, &StatusError{Code: resp.StatusCode, Message: errorMessage(resp)}
	}
}

func decodeReport(r io.Reader) (Report, error) {
	var rep Report
	if err := json.NewDecoder(r).Decode(&rep); err != nil {
		return Report{}, fmt.Errorf("decode payments response: %w", err)
	}
	return rep, nil
}

// errorMessage extracts {"error":"..."} from resp, falling back to the
// HTTP status text.
func errorMessage(resp *http.Response) string {
	fallback := http.StatusText(resp.StatusCode)
	if fallback == "" {
		fallback = "unexpected response"
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	if err != nil {
		return fallback
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(b, &body); err != nil || strings.TrimSpace(body.Error) == "" {
		return fallback
	}
	return body.Error
}

// NewestFirst returns a copy of r.Payments sorted by TransTime descending,
// then TransID descending, matching the server's order.
func (r Report) NewestFirst() []Payment {
	out := make([]Payment, len(r.Payments))
	copy(out, r.Payments)
	sortNewestFirst(out)
	return out
}

func sortNewestFirst(ps []Payment) {
	slices.SortStableFunc(ps, func(a, b Payment) int {
		if c := b.TransTime.Compare(a.TransTime); c != 0 {
			return c
		}
		return strings.Compare(b.TransID, a.TransID)
	})
}
