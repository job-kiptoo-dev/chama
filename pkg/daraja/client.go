package daraja

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Daraja base URLs.
const (
	SandboxBaseURL    = "https://sandbox.safaricom.co.ke"
	ProductionBaseURL = "https://api.safaricom.co.ke"
)

// RegisterURL API versions.
const (
	APIVersionV2 = "v2"
	APIVersionV1 = "v1"
)

// DefaultTimeout bounds every Daraja HTTP call.
const DefaultTimeout = 15 * time.Second

// SandboxMSISDN is the test phone number Daraja's sandbox accepts.
const SandboxMSISDN = "254708374149"

const (
	tokenPath     = "/oauth/v1/generate?grant_type=client_credentials"
	simulatePath  = "/mpesa/c2b/v1/simulate"
	maxRespBytes  = 1 << 20
	redactedValue = "[redacted]"
)

var (
	// ErrBadVersion is returned for a RegisterURL version other than v1/v2.
	ErrBadVersion = errors.New("daraja: api version must be v2 or v1")
	// ErrBadEnv is returned for an unknown Daraja environment.
	ErrBadEnv = errors.New("daraja: environment must be sandbox or production")
	// ErrEmptyToken means the OAuth response had no access token.
	ErrEmptyToken = errors.New("daraja: oauth response has no access_token")
	// ErrBadCallbackURL means a callback URL Daraja would reject.
	ErrBadCallbackURL = errors.New("daraja: invalid callback URL")
)

// bannedURLWords may not appear anywhere in a registered callback URL.
var bannedURLWords = []string{"mpesa", "safaricom", "exe", "exec", "cmd", "sql", "query"}

// APIError is a non-2xx Daraja response. Message is Safaricom's
// errorMessage with any credential or token redacted.
type APIError struct {
	Op         string
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("daraja: %s: HTTP %d", e.Op, e.StatusCode)
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// BaseURLFor maps sandbox/production to the Daraja base URL.
func BaseURLFor(env string) (string, error) {
	switch env {
	case "sandbox":
		return SandboxBaseURL, nil
	case "production":
		return ProductionBaseURL, nil
	default:
		return "", ErrBadEnv
	}
}

// Client calls the Daraja OAuth, C2B RegisterURL and C2B Simulate APIs.
type Client struct {
	baseURL        string
	consumerKey    string
	consumerSecret string
	http           *http.Client
}

// NewClient returns a Client for baseURL. A nil hc uses an http.Client with
// DefaultTimeout.
func NewClient(baseURL, consumerKey, consumerSecret string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: DefaultTimeout}
	}
	return &Client{
		baseURL:        strings.TrimRight(baseURL, "/"),
		consumerKey:    consumerKey,
		consumerSecret: consumerSecret,
		http:           hc,
	}
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
}

// Token fetches an OAuth access token using Basic auth.
func (c *Client) Token(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+tokenPath, nil)
	if err != nil {
		return "", fmt.Errorf("daraja: oauth: build request: %w", err)
	}
	req.SetBasicAuth(c.consumerKey, c.consumerSecret)
	var out tokenResponse
	if err := c.do(req, "oauth", "", &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", ErrEmptyToken
	}
	return out.AccessToken, nil
}

// RegisterURLRequest is the C2B RegisterURL body.
type RegisterURLRequest struct {
	ShortCode       string `json:"ShortCode"`
	ResponseType    string `json:"ResponseType"`
	ConfirmationURL string `json:"ConfirmationURL"`
	ValidationURL   string `json:"ValidationURL"`
}

// Response is the common Daraja success body. The originator field name
// keeps Daraja's own "Coversation" spelling.
type Response struct {
	OriginatorConversationID string `json:"OriginatorCoversationID"`
	ConversationID           string `json:"ConversationID"`
	ResponseCode             string `json:"ResponseCode"`
	ResponseDescription      string `json:"ResponseDescription"`
}

// RegisterURLPath returns the RegisterURL path for version v2 or v1.
func RegisterURLPath(version string) (string, error) {
	switch version {
	case APIVersionV2, APIVersionV1:
		return "/mpesa/c2b/" + version + "/registerurl", nil
	default:
		return "", ErrBadVersion
	}
}

// NewRegisterURLRequest builds a RegisterURL body with ResponseType
// "Completed", so Daraja completes the payment if validation is unreachable.
func NewRegisterURLRequest(shortCode, confirmationURL, validationURL string) RegisterURLRequest {
	return RegisterURLRequest{
		ShortCode:       shortCode,
		ResponseType:    "Completed",
		ConfirmationURL: confirmationURL,
		ValidationURL:   validationURL,
	}
}

// RegisterURL registers the C2B callback URLs using API version v2 or v1.
func (c *Client) RegisterURL(ctx context.Context, accessToken, version string, body RegisterURLRequest) (Response, error) {
	path, err := RegisterURLPath(version)
	if err != nil {
		return Response{}, err
	}
	var out Response
	if err := c.postJSON(ctx, "registerurl "+version, path, accessToken, body, &out); err != nil {
		return Response{}, err
	}
	return out, nil
}

// SimulateRequest is the sandbox C2B Simulate body.
type SimulateRequest struct {
	ShortCode     string `json:"ShortCode"`
	CommandID     string `json:"CommandID"`
	Amount        int64  `json:"Amount"`
	Msisdn        string `json:"Msisdn"`
	BillRefNumber string `json:"BillRefNumber"`
}

// NewSimulateRequest builds a Buy Goods simulate body. An empty msisdn uses
// SandboxMSISDN.
func NewSimulateRequest(shortCode string, amount int64, msisdn, billRef string) SimulateRequest {
	if msisdn == "" {
		msisdn = SandboxMSISDN
	}
	return SimulateRequest{
		ShortCode:     shortCode,
		CommandID:     "CustomerBuyGoodsOnline",
		Amount:        amount,
		Msisdn:        msisdn,
		BillRefNumber: billRef,
	}
}

// Simulate triggers a sandbox C2B payment. Callers must only use it against
// the sandbox; darajactl enforces that.
func (c *Client) Simulate(ctx context.Context, accessToken string, body SimulateRequest) (Response, error) {
	var out Response
	if err := c.postJSON(ctx, "simulate", simulatePath, accessToken, body, &out); err != nil {
		return Response{}, err
	}
	return out, nil
}

func (c *Client) postJSON(ctx context.Context, op, path, accessToken string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("daraja: %s: encode body: %w", op, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("daraja: %s: build request: %w", op, err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, op, accessToken, out)
}

type errorBody struct {
	RequestID    string `json:"requestId"`
	ErrorCode    string `json:"errorCode"`
	ErrorMessage string `json:"errorMessage"`
}

// do sends req and decodes a 2xx JSON body into out. Errors never contain
// the consumer key/secret or the access token.
func (c *Client) do(req *http.Request, op, accessToken string, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error includes the URL, which carries no secrets.
		return fmt.Errorf("daraja: %s: %w", op, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRespBytes))
	if err != nil {
		return fmt.Errorf("daraja: %s: read response: %w", op, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{Op: op, StatusCode: resp.StatusCode}
		// A non-JSON error body (e.g. a gateway HTML page) is deliberately
		// dropped: only the status is reported.
		var eb errorBody
		if json.Unmarshal(data, &eb) == nil {
			apiErr.Code = c.redact(eb.ErrorCode, accessToken)
			apiErr.Message = c.redact(eb.ErrorMessage, accessToken)
		}
		return apiErr
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("daraja: %s: decode response: invalid JSON", op)
	}
	return nil
}

// redact removes any credential or token echoed back in s.
func (c *Client) redact(s, accessToken string) string {
	for _, secret := range []string{c.consumerSecret, c.consumerKey, accessToken} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, redactedValue)
		}
	}
	return s
}

// CallbackURLs builds the confirmation and validation URLs
// <base>/hooks/c2b/<token>/confirmation|validation. base must be https and
// neither URL may contain a word Daraja rejects (case-insensitive).
func CallbackURLs(publicBaseURL, pathToken string) (confirmation, validation string, err error) {
	base := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", "", fmt.Errorf("%w: base URL must be https://", ErrBadCallbackURL)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", "", fmt.Errorf("%w: base URL must not have a query or fragment", ErrBadCallbackURL)
	}
	if pathToken == "" || strings.ContainsAny(pathToken, "/?#") {
		return "", "", fmt.Errorf("%w: path token is empty or not path-safe", ErrBadCallbackURL)
	}
	prefix := base + "/hooks/c2b/" + pathToken + "/"
	confirmation, validation = prefix+"confirmation", prefix+"validation"
	for _, s := range []string{confirmation, validation} {
		lower := strings.ToLower(s)
		for _, w := range bannedURLWords {
			if strings.Contains(lower, w) {
				// Name the word only; the URL contains the secret token.
				return "", "", fmt.Errorf("%w: contains banned word %q", ErrBadCallbackURL, w)
			}
		}
	}
	return confirmation, validation, nil
}

// RedactToken replaces every occurrence of token in s with its first four
// characters followed by "...".
func RedactToken(s, token string) string {
	if token == "" {
		return s
	}
	keep := token
	if len(keep) > 4 {
		keep = keep[:4]
	}
	return strings.ReplaceAll(s, token, keep+"...")
}
