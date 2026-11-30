// Package api talks to a Shipline instance with the device token.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client calls one Shipline instance.
type Client struct {
	URL   string
	Token string
	HTTP  *http.Client
}

// New returns a client with a sensible timeout.
func New(url, token string) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), Token: token, HTTP: &http.Client{Timeout: 60 * time.Second}}
}

// Error is an answer the server gave that is not a success. For a broken rule (409) Message is
// the rule in the owner's words.
type Error struct {
	Status  int
	Message string
	Code    string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the server answered %d", e.Status)
	}
	return e.Message
}

// Do sends a JSON request and decodes a JSON answer into out (which may be nil).
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode the request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, reader)
	if err != nil {
		return fmt.Errorf("build the request: %w", err)
	}
	if body != nil {
		req.Header.Set("content-type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("authorization", "Bearer "+c.Token)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("reach %s: %w", c.URL, err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("read the answer from %s: %w", c.URL, err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		failure := &Error{Status: res.StatusCode}
		var payload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if json.Unmarshal(data, &payload) == nil {
			failure.Message, failure.Code = payload.Error, payload.Code
		}
		if res.StatusCode == http.StatusUnauthorized {
			failure.Message = "not signed in: run `shipline login`"
		}
		return failure
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("the answer from %s%s is not the JSON expected: %w", c.URL, path, err)
	}
	return nil
}

// Op runs one named operation (POST /api/ops) and decodes its result into out.
func (c *Client) Op(ctx context.Context, name string, input, out any) error {
	var answer struct {
		Result json.RawMessage `json:"result"`
	}
	if input == nil {
		input = struct{}{}
	}
	request := struct {
		Op    string `json:"op"`
		Input any    `json:"input"`
	}{Op: name, Input: input}
	if err := c.Do(ctx, http.MethodPost, "/api/ops", request, &answer); err != nil {
		return err
	}
	if out == nil || len(answer.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(answer.Result, out); err != nil {
		return fmt.Errorf("the result of %s is not the JSON expected: %w", name, err)
	}
	return nil
}
