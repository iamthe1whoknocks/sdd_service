package rag

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// newDebugClient builds a client whose transport logs into an in-memory
// observer, mirroring what OllamaClient.Debug installs at startup.
func newDebugClient(maxBody int) (*http.Client, *observer.ObservedLogs) {
	core, obs := observer.New(zapcore.DebugLevel)
	return &http.Client{Transport: &debugTransport{
		base:    http.DefaultTransport,
		log:     zap.New(core),
		maxBody: maxBody,
	}}, obs
}

func fieldsOf(t *testing.T, obs *observer.ObservedLogs, msg string) map[string]any {
	t.Helper()
	for _, e := range obs.All() {
		if e.Message == msg {
			return e.ContextMap()
		}
	}
	t.Fatalf("no %q entry among %d logs", msg, obs.Len())
	return nil
}

// The prompt that goes in and the answer that comes out must both be readable
// from a single log entry — that is the whole point of the debug layer.
func TestDebugTransportLogsRequestAndResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(got), "что такое XSS?") {
			t.Errorf("server saw body %q", got)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"model":"qwen2.5:3b","response":"ответ","done":true,"done_reason":"stop"}`)
	}))
	defer srv.Close()

	client, obs := newDebugClient(0)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/generate",
		strings.NewReader(`{"model":"qwen2.5:3b","prompt":"что такое XSS?","stream":false}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	// The caller must still be able to read the body: the transport restores
	// the stream after logging it.
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read response body after logging: %v", err)
	}
	if !strings.Contains(string(body), "ответ") {
		t.Errorf("caller got body %q, want the original payload", body)
	}

	fields := fieldsOf(t, obs, "ollama exchange")
	if fields["endpoint"] != "/api/generate" {
		t.Errorf("endpoint = %v", fields["endpoint"])
	}
	if fields["model"] != "qwen2.5:3b" {
		t.Errorf("model = %v, want the model from the request body", fields["model"])
	}
	if fields["status"].(int64) != 200 {
		t.Errorf("status = %v", fields["status"])
	}
	if !strings.Contains(fields["request"].(string), "что такое XSS?") {
		t.Errorf("request field %q lacks the prompt", fields["request"])
	}
	if !strings.Contains(fields["response"].(string), `"done_reason":"stop"`) {
		t.Errorf("response field %q lacks done_reason", fields["response"])
	}
	// Byte counters let the operator spot an oversized prompt without opening
	// the payload.
	if fields["request_bytes"].(int64) <= 0 || fields["response_bytes"].(int64) <= 0 {
		t.Errorf("byte counters = %v / %v", fields["request_bytes"], fields["response_bytes"])
	}
}

// Error responses are the reason to turn debugging on, so they must be visible
// at the default info level too.
func TestDebugTransportLogsErrorStatusAtWarn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":"model not loaded"}`)
	}))
	defer srv.Close()

	client, obs := newDebugClient(0)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/generate", strings.NewReader(`{"model":"x"}`))

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	fields := fieldsOf(t, obs, "ollama exchange")
	if fields["status"].(int64) != 502 {
		t.Errorf("status = %v, want 502", fields["status"])
	}
	if !strings.Contains(fields["response"].(string), "model not loaded") {
		t.Errorf("response field %q lacks the error text", fields["response"])
	}
	if obs.All()[0].Level != zapcore.WarnLevel {
		t.Errorf("level = %v, want WARN for a 5xx response", obs.All()[0].Level)
	}
}

// Ollama down: the dumped request is the evidence, so it must be logged even
// when there is no response at all.
func TestDebugTransportLogsTransportFailure(t *testing.T) {
	client, obs := newDebugClient(0)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://127.0.0.1:1/api/generate",
		strings.NewReader(`{"model":"qwen2.5:3b","prompt":"probe"}`))

	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected a connection error")
	}

	fields := fieldsOf(t, obs, "ollama request failed")
	if !strings.Contains(fields["request"].(string), "probe") {
		t.Errorf("request field %q lacks the prompt", fields["request"])
	}
}

// Long bodies are cut to the configured cap, with the original size reported,
// so a 1 MB document upload does not destroy the terminal.
func TestDebugTransportTruncatesBodies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, strings.Repeat("y", 5000))
	}))
	defer srv.Close()

	client, obs := newDebugClient(100)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/generate",
		strings.NewReader(`{"model":"m","prompt":"`+strings.Repeat("x", 5000)+`"}`))

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if len(obs.All()) != 1 {
		t.Fatalf("log entries = %d, want 1", len(obs.All()))
	}
	fields := obs.All()[0].ContextMap()
	for _, key := range []string{"request", "response"} {
		line := fields[key].(string)
		if !strings.Contains(line, "[truncated, ") {
			t.Errorf("%s = %q, want a truncation marker", key, line)
		}
		// The payload part must not exceed the cap by more than the marker.
		if payload, _, ok := strings.Cut(line, "... [truncated, "); ok {
			if len(payload) > 100 {
				t.Errorf("%s payload len = %d, want <= 100", key, len(payload))
			}
		} else {
			t.Errorf("%s = %q, want truncation marker", key, line)
		}
	}
	// Counters stay exact even when the logged body is cut.
	if fields["request_bytes"].(int64) <= 5000 {
		t.Errorf("request_bytes = %v, want the uncut size", fields["request_bytes"])
	}
}

// A logged entry must be one physical line: raw newlines inside a plain-text
// error page would otherwise break `compose logs | grep`.
func TestLogLineKeepsEntryOnOneLine(t *testing.T) {
	got := logLine([]byte("<html>\r\n500 Internal Server Error\n</html>"), 0)
	if strings.ContainsAny(got, "\n\r") {
		t.Errorf("logLine = %q, want escaped newlines", got)
	}
}

func TestDebugLogEnabledParsing(t *testing.T) {
	cases := map[string]bool{
		"":        false,
		"1":       true,
		"2":       true,
		"true":    true,
		"on":      true,
		"0":       false,
		"false":   false,
		"off":     false,
		"verbose": true, // unknown values switch it on: presence means intent
	}
	for raw, want := range cases {
		t.Setenv(debugEnvFlag, raw)
		if got := DebugLogEnabled(); got != want {
			t.Errorf("OLLAMA_DEBUG=%q -> %v, want %v", raw, got, want)
		}
	}
}

func TestEnvDebugMaxBytes(t *testing.T) {
	cases := map[string]int{"": 0, "0": 0, "-5": 0, "abc": 0, "2048": 2048}
	for raw, want := range cases {
		t.Setenv(debugEnvMaxByte, raw)
		if got := envDebugMaxBytes(); got != want {
			t.Errorf("OLLAMA_DEBUG_MAX_BYTES=%q -> %d, want %d", raw, got, want)
		}
	}
}

// OllamaClient.Debug must not change the observable behaviour of the client:
// the same call still works, it just gets logged.
func TestClientDebugKeepsBehaviour(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"response":"ok"}`)
	}))
	defer srv.Close()

	core, obs := observer.New(zapcore.DebugLevel)
	c := &OllamaClient{BaseURL: srv.URL, EmbedModel: "e", LLMModel: "l", client: &http.Client{}}
	c.Debug(zap.New(core))

	answer, err := c.GenerateAnswer(t.Context(), "prompt")
	if err != nil {
		t.Fatal(err)
	}
	if answer != "ok" {
		t.Errorf("answer = %q", answer)
	}
	if obs.Len() == 0 {
		t.Error("Debug installed no logging")
	}
}
