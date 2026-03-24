package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type headerFlags []string

func (h *headerFlags) String() string {
	return strings.Join(*h, ", ")
}

func (h *headerFlags) Set(value string) error {
	*h = append(*h, value)
	return nil
}

type bridge struct {
	baseURL        string
	httpClient     *http.Client
	headers        http.Header
	stdoutMu       sync.Mutex
	sessionMu      sync.RWMutex
	sessionID      string
	legacyMu       sync.Mutex
	legacyEndpoint string
	legacyStarted  bool
	verbose        bool
}

func main() {
	var customHeaders headerFlags
	insecure := flag.Bool("insecure", false, "Skip TLS certificate verification.")
	verbose := flag.Bool("verbose", false, "Write bridge logs to stderr.")
	flag.Var(&customHeaders, "header", "Extra HTTP header in 'Name: Value' format. Repeatable.")
	flag.Parse()

	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: mcp-remote-lite [--header 'Name: Value'] [--insecure] [--verbose] <url>")
		os.Exit(2)
	}

	baseURL := flag.Arg(0)
	if _, err := url.Parse(baseURL); err != nil {
		fmt.Fprintf(os.Stderr, "invalid URL: %v\n", err)
		os.Exit(2)
	}

	headers, err := parseHeaders(customHeaders)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid header: %v\n", err)
		os.Exit(2)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if *insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	b := &bridge{
		baseURL: baseURL,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   0,
		},
		headers: headers,
		verbose: *verbose,
	}

	if err := b.run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func parseHeaders(values []string) (http.Header, error) {
	headers := make(http.Header)
	for _, raw := range values {
		name, value, ok := strings.Cut(raw, ":")
		if !ok {
			return nil, fmt.Errorf("expected 'Name: Value', got %q", raw)
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" {
			return nil, fmt.Errorf("empty header name in %q", raw)
		}
		headers.Add(name, value)
	}
	return headers, nil
}

func (b *bridge) run() error {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if !json.Valid([]byte(line)) {
			b.logf("ignoring non-JSON stdin line")
			continue
		}

		if err := b.forward([]byte(line)); err != nil {
			return err
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	return nil
}

func (b *bridge) forward(payload []byte) error {
	resp, err := b.post(b.baseURL, payload)
	if err == nil {
		return b.handleResponse(resp)
	}

	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) || (statusErr.StatusCode != http.StatusNotFound && statusErr.StatusCode != http.StatusMethodNotAllowed) {
		return err
	}

	b.logf("POST %s returned %d, falling back to legacy SSE", b.baseURL, statusErr.StatusCode)

	endpoint, startErr := b.ensureLegacySSE()
	if startErr != nil {
		return err
	}

	resp, err = b.post(endpoint, payload)
	if err != nil {
		return err
	}
	return b.handleResponse(resp)
}

func (b *bridge) post(target string, payload []byte) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create POST request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "mcp-remote-lite/0.1")

	b.sessionMu.RLock()
	sessionID := b.sessionID
	b.sessionMu.RUnlock()
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}

	copyHeaders(req.Header, b.headers)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", target, err)
	}
	if sessionID := resp.Header.Get("Mcp-Session-Id"); sessionID != "" {
		b.sessionMu.Lock()
		b.sessionID = sessionID
		b.sessionMu.Unlock()
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && json.Valid(trimmed) {
			_ = b.writeMessage(trimmed)
		}
		return nil, &httpStatusError{StatusCode: resp.StatusCode, URL: target}
	}
	return resp, nil
}

func (b *bridge) handleResponse(resp *http.Response) error {
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusAccepted || resp.ContentLength == 0 {
		return nil
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	switch {
	case strings.Contains(contentType, "text/event-stream"):
		return b.consumeSSE(resp.Body, false)
	default:
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("read response body: %w", err)
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 {
			return nil
		}
		return b.writeMessage(trimmed)
	}
}

func (b *bridge) ensureLegacySSE() (string, error) {
	b.legacyMu.Lock()
	defer b.legacyMu.Unlock()

	if b.legacyStarted {
		return b.legacyEndpoint, nil
	}

	req, err := http.NewRequest(http.MethodGet, b.baseURL, nil)
	if err != nil {
		return "", fmt.Errorf("create legacy SSE request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	copyHeaders(req.Header, b.headers)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("connect legacy SSE: %w", err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return "", fmt.Errorf("connect legacy SSE: %s %s", resp.Status, strings.TrimSpace(string(body)))
	}

	endpointCh := make(chan string, 1)
	errCh := make(chan error, 1)

	go func() {
		err := b.consumeLegacySSE(resp.Body, endpointCh)
		if err != nil {
			errCh <- err
		}
	}()

	select {
	case endpoint := <-endpointCh:
		b.legacyEndpoint = resolveURL(b.baseURL, endpoint)
		b.legacyStarted = true
		return b.legacyEndpoint, nil
	case err := <-errCh:
		return "", err
	case <-time.After(15 * time.Second):
		return "", errors.New("timed out waiting for legacy SSE endpoint")
	}
}

func (b *bridge) consumeLegacySSE(body io.ReadCloser, endpointCh chan<- string) error {
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024)

	var eventName string
	var data []string
	endpointSent := false

	flush := func() error {
		if len(data) == 0 {
			eventName = ""
			return nil
		}

		payload := strings.Join(data, "\n")
		switch eventName {
		case "endpoint":
			if !endpointSent {
				endpointCh <- payload
				endpointSent = true
			}
		case "", "message":
			if strings.TrimSpace(payload) != "" {
				if err := b.writeMessage([]byte(payload)); err != nil {
					return err
				}
			}
		}

		eventName = ""
		data = data[:0]
		return nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read legacy SSE: %w", err)
	}
	return flush()
}

func (b *bridge) consumeSSE(reader io.Reader, expectEndpoint bool) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024)

	var eventName string
	var data []string

	flush := func() error {
		if len(data) == 0 {
			eventName = ""
			return nil
		}

		payload := strings.Join(data, "\n")
		if !expectEndpoint || eventName == "message" || eventName == "" {
			if strings.TrimSpace(payload) != "" {
				if err := b.writeMessage([]byte(payload)); err != nil {
					return err
				}
			}
		}

		eventName = ""
		data = data[:0]
		return nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read SSE stream: %w", err)
	}
	return flush()
}

func (b *bridge) writeMessage(payload []byte) error {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil
	}

	b.stdoutMu.Lock()
	defer b.stdoutMu.Unlock()

	if _, err := os.Stdout.Write(trimmed); err != nil {
		return fmt.Errorf("write stdout: %w", err)
	}
	if _, err := os.Stdout.Write([]byte("\n")); err != nil {
		return fmt.Errorf("write stdout newline: %w", err)
	}
	return nil
}

func (b *bridge) logf(format string, args ...any) {
	if !b.verbose {
		return
	}
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

func resolveURL(baseURL, ref string) string {
	base, err := url.Parse(baseURL)
	if err != nil {
		return ref
	}
	target, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return base.ResolveReference(target).String()
}

func copyHeaders(dst, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

type httpStatusError struct {
	StatusCode int
	URL        string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("POST %s returned HTTP %d", e.URL, e.StatusCode)
}
