package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	chamaPath   = "/api/chama"
	membersPath = "/api/members"
)

// Registry API error codes the app reacts to.
const (
	CodeChamaNotFound = "chama_not_found"
	CodeDuplicateName = "duplicate_name"
)

// ErrChamaNotFound means no chama is set up yet. A *APIError with code
// chama_not_found (HTTP 404 or 409) matches it with errors.Is.
var ErrChamaNotFound = errors.New("chama not set up")

// APIError is a non-2xx registry API response other than 401. Code is the
// server's machine-readable code ("" if absent) and Message its
// human-readable text.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("server returned %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("server returned %d (%s): %s", e.Status, e.Code, e.Message)
}

// Is reports whether target is ErrChamaNotFound and e says so.
func (e *APIError) Is(target error) bool {
	return target == ErrChamaNotFound && e.Code == CodeChamaNotFound &&
		(e.Status == http.StatusNotFound || e.Status == http.StatusConflict)
}

// Chama is the GET/PUT /api/chama response.
type Chama struct {
	ID                       int64     `json:"id"`
	Name                     string    `json:"name"`
	ShortCode                string    `json:"short_code"`
	MonthlyContributionCents *int64    `json:"monthly_contribution_cents"`
	CreatedAt                time.Time `json:"created_at"`
}

// Member is one chama member.
type Member struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Archived   bool       `json:"archived"`
	ArchivedAt *time.Time `json:"archived_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

// MembersResponse is the GET /api/members response.
type MembersResponse struct {
	Members []Member `json:"members"`
}

// LinkResult is the PUT /api/payments/{trans_id}/link response.
type LinkResult struct {
	TransID  string `json:"trans_id"`
	MemberID *int64 `json:"member_id"`
	Match    string `json:"match"`
}

// GetChama returns the chama, or an error matching ErrChamaNotFound.
func (c *Client) GetChama(ctx context.Context) (Chama, error) {
	var ch Chama
	if err := c.do(ctx, http.MethodGet, chamaPath, nil, &ch); err != nil {
		return Chama{}, err
	}
	return ch, nil
}

// PutChama creates or updates the chama. A nil contributionCents clears the
// monthly contribution (the field is always sent; the server requires it).
func (c *Client) PutChama(ctx context.Context, name string, contributionCents *int64) (Chama, error) {
	body := struct {
		Name                     string `json:"name"`
		MonthlyContributionCents *int64 `json:"monthly_contribution_cents"`
	}{Name: name, MonthlyContributionCents: contributionCents}
	var ch Chama
	if err := c.do(ctx, http.MethodPut, chamaPath, body, &ch); err != nil {
		return Chama{}, err
	}
	return ch, nil
}

// ListMembers returns the members sorted by name; archived ones only when
// includeArchived is set. No chama gives an empty list.
func (c *Client) ListMembers(ctx context.Context, includeArchived bool) ([]Member, error) {
	path := membersPath + "?include_archived=" + strconv.FormatBool(includeArchived)
	var resp MembersResponse
	if err := c.do(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Members == nil {
		resp.Members = []Member{}
	}
	return resp.Members, nil
}

// CreateMember adds a member. Without allowDup, a name an active member
// already has fails with an *APIError with Code CodeDuplicateName.
func (c *Client) CreateMember(ctx context.Context, name string, allowDup bool) (Member, error) {
	body := struct {
		Name               string `json:"name"`
		AllowDuplicateName bool   `json:"allow_duplicate_name"`
	}{Name: name, AllowDuplicateName: allowDup}
	var m Member
	if err := c.do(ctx, http.MethodPost, membersPath, body, &m); err != nil {
		return Member{}, err
	}
	return m, nil
}

// UpdateMember renames (name non-nil) and/or archives or unarchives
// (archived non-nil) member id.
func (c *Client) UpdateMember(ctx context.Context, id int64, name *string, archived *bool, allowDup bool) (Member, error) {
	body := struct {
		Name               *string `json:"name,omitempty"`
		Archived           *bool   `json:"archived,omitempty"`
		AllowDuplicateName bool    `json:"allow_duplicate_name,omitempty"`
	}{Name: name, Archived: archived, AllowDuplicateName: allowDup}
	var m Member
	path := membersPath + "/" + strconv.FormatInt(id, 10)
	if err := c.do(ctx, http.MethodPatch, path, body, &m); err != nil {
		return Member{}, err
	}
	return m, nil
}

// SetLink links payment transID to memberID, or marks it as not a member
// payment when memberID is nil.
func (c *Client) SetLink(ctx context.Context, transID string, memberID *int64) (LinkResult, error) {
	body := struct {
		MemberID *int64 `json:"member_id"`
	}{MemberID: memberID}
	var res LinkResult
	if err := c.do(ctx, http.MethodPut, linkPath(transID), body, &res); err != nil {
		return LinkResult{}, err
	}
	return res, nil
}

// ClearLink removes the manual link of transID so automatic matching
// applies again.
func (c *Client) ClearLink(ctx context.Context, transID string) error {
	return c.do(ctx, http.MethodDelete, linkPath(transID), nil, nil)
}

func linkPath(transID string) string {
	return "/api/payments/" + url.PathEscape(transID) + "/link"
}

// do sends one registry API request. body (if non-nil) is sent as JSON and
// a 2xx response is decoded into out (if non-nil). 401 gives
// ErrUnauthorized and any other non-2xx status a *APIError. Errors never
// contain the token.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: Timeout}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request %s %s: %w", method, strings.SplitN(path, "?", 2)[0], err)
	}
	defer func() {
		// The body is fully handled below; a close error cannot change the
		// outcome, so it is intentionally dropped here.
		_ = resp.Body.Close()
	}()

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrUnauthorized
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return apiError(resp)
	case out == nil:
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// apiError reads {"error","code"} from resp, falling back to the status
// text for the message.
func apiError(resp *http.Response) *APIError {
	e := &APIError{Status: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	if e.Message == "" {
		e.Message = "unexpected response"
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	if err != nil {
		return e
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		return e
	}
	if msg := strings.TrimSpace(body.Error); msg != "" {
		e.Message = msg
	}
	e.Code = strings.TrimSpace(body.Code)
	return e
}
