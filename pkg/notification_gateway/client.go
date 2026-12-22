package notification_gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dv-net/dv-merchant/pkg/logger"
)

const (
	sendPath       = "/notifications"
	requestTimeout = 10 * time.Second
)

// Request is one notification payload.
type Request struct {
	ExternalID string         `json:"external_id"`
	Channel    string         `json:"channel"`
	To         string         `json:"to"`
	Locale     string         `json:"locale"`
	Slug       string         `json:"slug"`
	Data       map[string]any `json:"data"`
}

// StatusError is a non-success gateway response. The response body is discarded.
type StatusError struct {
	Status int
	URL    string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("notification gateway status %d", e.Status)
}

// Client posts notifications with a bearer token.
type Client struct {
	baseURL   string
	http      *http.Client
	log       logger.Logger
	logStatus bool
}

// New builds a client. baseURL is the gateway prefix; Send appends /notifications.
func New(baseURL string, log logger.Logger, logStatus bool) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		http: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		log:       log,
		logStatus: logStatus,
	}
}

// Send posts one notification. The access token is a bearer credential and is not logged.
func (c *Client) Send(ctx context.Context, accessToken string, req Request) error {
	if c.baseURL == "" {
		return errors.New("notification gateway base url is empty")
	}
	if req.Data == nil {
		req.Data = map[string]any{}
	}

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("prepare notification: %w", err)
	}

	targetURL := c.baseURL + sendPath
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("prepare request: %w", err)
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)

	if c.logStatus {
		c.log.Infow("[notification-gateway] sending request",
			"method", http.MethodPost,
			"url", targetURL,
		)
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return fmt.Errorf("send notification: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			c.log.Errorw("failed to close response body", "error", closeErr)
		}
	}()

	if _, err = io.Copy(io.Discard, resp.Body); err != nil {
		return fmt.Errorf("read response body: %w", err)
	}
	if c.logStatus {
		c.log.Infow("[notification-gateway] received response",
			"status", resp.StatusCode,
			"url", targetURL,
		)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &StatusError{Status: resp.StatusCode, URL: targetURL}
	}
	return nil
}
