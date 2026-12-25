package oauth

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/goccy/go-json"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const defaultTimeout = 10 * time.Second

// StatusError is a non-success response. The body is discarded so secrets and tokens are not retained.
type StatusError struct {
	Status int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("identity service status %d", e.Status)
}

// Client calls the identity service. It does not store cookies.
type Client struct {
	baseURL string
	http    *http.Client
}

func New(baseURL string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		http: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

type InstallationClient struct {
	UUID   string
	Secret string
}

type TokenPair struct {
	AccessToken  string
	RefreshToken string
}

type User struct {
	UUID     uuid.UUID       `json:"uuid"`
	Balance  decimal.Decimal `json:"balance"`
	Telegram *string         `json:"telegram"`
}

type TopUpAddress struct {
	CurrencyID string `json:"currency_id"`
	Blockchain string `json:"blockchain"`
	Address    string `json:"address"`
}

func (c *Client) CreateInstallation(ctx context.Context) (InstallationClient, error) {
	var out struct {
		UUID         string `json:"uuid"`
		ClientSecret string `json:"client_secret"`
	}
	if err := c.post(ctx, "/installation-clients", nil, &out); err != nil {
		return InstallationClient{}, err
	}
	if out.UUID == "" || out.ClientSecret == "" {
		return InstallationClient{}, fmt.Errorf("identity service returned an empty installation client")
	}
	return InstallationClient{UUID: out.UUID, Secret: out.ClientSecret}, nil
}

func (c *Client) RequestEmailCode(ctx context.Context, email, clientUUID, clientSecret string) error {
	body := map[string]string{
		"email":         email,
		"client_uuid":   clientUUID,
		"client_secret": clientSecret,
	}
	return c.post(ctx, "/auth/request-email-code", body, nil)
}

func (c *Client) ExchangeEmailCode(ctx context.Context, email, code, clientUUID, clientSecret string) (TokenPair, error) {
	body := map[string]string{
		"email":         email,
		"code":          code,
		"client_uuid":   clientUUID,
		"client_secret": clientSecret,
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := c.post(ctx, "/auth/exchange-email-code", body, &out); err != nil {
		return TokenPair{}, err
	}
	if out.AccessToken == "" || out.RefreshToken == "" {
		return TokenPair{}, fmt.Errorf("identity service returned an empty token pair")
	}
	return TokenPair{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}, nil
}

func (c *Client) CurrentUser(ctx context.Context, accessToken string) (User, error) {
	var out User
	if err := c.do(ctx, http.MethodGet, "/user", accessToken, nil, &out); err != nil {
		return User{}, err
	}
	if out.UUID == uuid.Nil {
		return User{}, fmt.Errorf("identity service returned an empty user")
	}
	return out, nil
}

// RevokeSession deletes one identity oauth session. It does not end the user's other sessions.
func (c *Client) RevokeSession(ctx context.Context, accessToken, sessionID string) error {
	id, err := uuid.Parse(sessionID)
	if err != nil || id == uuid.Nil {
		return fmt.Errorf("identity session id is invalid")
	}
	return c.do(ctx, http.MethodDelete, "/user/oauth-sessions/"+id.String(), accessToken, nil, nil)
}

func (c *Client) TopUpAddresses(ctx context.Context, accessToken string) ([]TopUpAddress, error) {
	var out []TopUpAddress
	if err := c.do(ctx, http.MethodGet, "/user/top-up-addresses", accessToken, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []TopUpAddress{}
	}
	return out, nil
}

func (c *Client) Refresh(ctx context.Context, refreshToken string) (TokenPair, error) {
	body := map[string]string{"refresh_token": refreshToken}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := c.post(ctx, "/auth/refresh", body, &out); err != nil {
		return TokenPair{}, err
	}
	if out.AccessToken == "" || out.RefreshToken == "" {
		return TokenPair{}, fmt.Errorf("identity service returned an empty token pair")
	}
	return TokenPair{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}, nil
}

func (c *Client) post(ctx context.Context, path string, body any, dest any) error {
	return c.do(ctx, http.MethodPost, path, "", body, dest)
}

func (c *Client) do(ctx context.Context, method, path, accessToken string, body any, dest any) error {
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode identity request: %w", err)
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, payload)
	if err != nil {
		return fmt.Errorf("prepare identity request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("send identity request: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read identity response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &StatusError{Status: resp.StatusCode}
	}
	if dest == nil {
		return nil
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("decode identity response: %w", err)
	}
	if len(envelope.Data) == 0 {
		return fmt.Errorf("identity service returned an empty payload")
	}
	if err := json.Unmarshal(envelope.Data, dest); err != nil {
		return fmt.Errorf("decode identity response: %w", err)
	}
	return nil
}
