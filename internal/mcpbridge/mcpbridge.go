// Package mcpbridge lets an agent that can only start an MCP server as a command reach Shipline's
// MCP server over HTTP with the sign-in this machine already has. Antigravity and Gemini CLI can
// send fixed headers but cannot ask a program for them, so the alternative would be a token
// written into their settings or a second sign-in in the browser. The bridge speaks MCP over
// stdin and stdout (one JSON-RPC message per line) and passes each message on to the server's
// Streamable HTTP endpoint.
package mcpbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// maxMessage is the longest message read from either side: a tool result can hold a whole board.
const maxMessage = 32 << 20

// Serve passes messages between an agent on in and out and the MCP endpoint at url, signed in
// with token, until in ends or ctx is done. A message the server cannot be asked about is
// answered to the agent as a JSON-RPC error, so the agent hears why instead of waiting.
func Serve(ctx context.Context, client *http.Client, url, token string, in io.Reader, out io.Writer) error {
	var write sync.Mutex
	emit := func(message []byte) {
		write.Lock()
		defer write.Unlock()
		_, _ = out.Write(append(bytes.TrimSpace(message), '\n'))
	}
	// The server names the session, when it keeps one, in answer to the first message.
	var session sync.Map
	var pending sync.WaitGroup
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 0, 64*1024), maxMessage)
	for lines.Scan() {
		message := bytes.TrimSpace(lines.Bytes())
		if len(message) == 0 {
			continue
		}
		// A copy: the scanner reuses its buffer for the next line.
		message = append([]byte(nil), message...)
		pending.Add(1)
		go func() {
			defer pending.Done()
			if err := forward(ctx, client, url, token, &session, message, emit); err != nil {
				refuse(message, err, emit)
			}
		}()
	}
	pending.Wait()
	return lines.Err()
}

// forward sends one message and passes on whatever the server answers: one JSON message, or a
// stream of them.
func forward(ctx context.Context, client *http.Client, url, token string, session *sync.Map, message []byte, emit func([]byte)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(message))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "application/json, text/event-stream")
	req.Header.Set("authorization", "Bearer "+token)
	if id, ok := session.Load("id"); ok {
		req.Header.Set("mcp-session-id", id.(string))
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("the Shipline instance could not be reached: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if id := res.Header.Get("mcp-session-id"); id != "" {
		session.Store("id", id)
	}
	if res.StatusCode == http.StatusUnauthorized {
		return errors.New("this machine's sign-in was not accepted by Shipline: run `shipline login`")
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		return fmt.Errorf("the Shipline instance answered %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	if strings.HasPrefix(res.Header.Get("content-type"), "text/event-stream") {
		return events(res.Body, emit)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxMessage))
	if err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	// A notification is accepted without a body.
	if len(bytes.TrimSpace(body)) > 0 {
		var compact bytes.Buffer
		if err := json.Compact(&compact, body); err != nil {
			return fmt.Errorf("the answer is not JSON: %w", err)
		}
		emit(compact.Bytes())
	}
	return nil
}

// events reads a server-sent event stream and passes on the data of each event as one message.
func events(body io.Reader, emit func([]byte)) error {
	lines := bufio.NewScanner(body)
	lines.Buffer(make([]byte, 0, 64*1024), maxMessage)
	var data []string
	flush := func() {
		if len(data) > 0 {
			emit([]byte(strings.Join(data, "")))
		}
		data = nil
	}
	for lines.Scan() {
		line := lines.Text()
		if line == "" {
			flush()
		} else if value, found := strings.CutPrefix(line, "data:"); found {
			data = append(data, strings.TrimPrefix(value, " "))
		}
	}
	flush()
	return lines.Err()
}

// refuse answers a request that could not be passed on. A notification has no id and gets no answer.
func refuse(message []byte, why error, emit func([]byte)) {
	var request struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(message, &request) != nil || len(request.ID) == 0 || string(request.ID) == "null" {
		return
	}
	answer, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      request.ID,
		"error":   map[string]any{"code": -32000, "message": why.Error()},
	})
	if err == nil {
		emit(answer)
	}
}
