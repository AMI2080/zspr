// Package client sends HTTP requests once, without redirects or retries.
package client

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// DefaultTimeout limits a whole exchange, including reading the body.
const DefaultTimeout = 30 * time.Second

// Client sends requests with a time limit.
type Client struct {
	http *http.Client
}

// Response is a fully read HTTP response.
type Response struct {
	StatusCode int
	Status     string // Such as "404 Not Found".
	Header     http.Header
	Body       []byte
}

// New returns a client that allows timeout for each whole exchange.
func New(timeout time.Duration) *Client {
	return &Client{http: &http.Client{
		Transport: http.DefaultTransport.(*http.Transport).Clone(),
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// Send sends req once. Every HTTP status is a Response, not an error.
func (c *Client) Send(req *http.Request) (*Response, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.describe(req, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, c.describe(req, err)
	}
	return &Response{StatusCode: resp.StatusCode, Status: resp.Status, Header: resp.Header, Body: body}, nil
}

// describe names only the host, because a full URL can contain private values.
func (c *Client) describe(req *http.Request, err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("the request to %s timed out (limit %s)", req.URL.Host, c.http.Timeout)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return fmt.Errorf("the request to %s failed: %w", req.URL.Host, err)
}
