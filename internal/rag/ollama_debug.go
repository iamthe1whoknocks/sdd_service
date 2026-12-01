package rag

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
)

// Debug env knobs, read once when the client is wired up:
//
//	OLLAMA_DEBUG            non-empty — turn request/response logging on
//	OLLAMA_DEBUG_MAX_BYTES  truncate logged bodies to N bytes (0/unset = full)
const (
	debugEnvFlag    = "OLLAMA_DEBUG"
	debugEnvMaxByte = "OLLAMA_DEBUG_MAX_BYTES"
)

// DebugLogEnabled reports whether OLLAMA_DEBUG asks for full LLM traffic
// logging. Called from main so the startup log states the mode explicitly.
//
// "0"/"false"/"off" switch it off; any other non-empty value (including Ollama's
// own "1"/"2" levels) switches it on, so one variable can drive both the app dump
// and the ollama container debug logs.
func DebugLogEnabled() bool {
	raw := strings.TrimSpace(os.Getenv(debugEnvFlag))
	if raw == "" || raw == "0" || strings.EqualFold(raw, "false") || strings.EqualFold(raw, "off") {
		return false
	}
	return true
}

// Debug installs a logging transport that dumps the complete body of every
// Ollama request and response. It returns the receiver so it chains at
// construction:
//
//	ollama := rag.NewOllamaClient().Debug(zapLogger)
//
// Opt-in on purpose, and separate from LOG_LEVEL: prompt bodies are large, so
// gating on the level alone would flood the output with the startup re-index
// of hundreds of documents. The dumps still go out at Debug level, meaning
// both switches are needed to see them — OLLAMA_DEBUG=1 and LOG_LEVEL=debug.
func (c *OllamaClient) Debug(log *zap.Logger) *OllamaClient {
	c.client = &http.Client{
		Transport: &debugTransport{
			base:    http.DefaultTransport,
			log:     log,
			maxBody: envDebugMaxBytes(),
		},
	}
	return c
}

// envDebugMaxBytes reads the logged-body cap. Unset, unparsable or
// non-positive values mean "no limit".
func envDebugMaxBytes() int {
	raw := os.Getenv(debugEnvMaxByte)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// debugTransport wraps an http.RoundTripper and logs the full bodies of one
// Ollama round-trip: the request the service sends (rendered prompt, or a
// batch of chunks) and the answer it gets back. Installed only through
// OllamaClient.Debug, so the default client pays nothing.
//
// Bodies are buffered in order to be logged, which is acceptable while every
// call is non-streaming (stream:false) and bounded by the document limit.
// Enabling streaming later means logging NDJSON lines as they arrive instead.
type debugTransport struct {
	base http.RoundTripper
	log  *zap.Logger
	// maxBody truncates logged bodies; 0 means unlimited.
	maxBody int
	// exchange numbers the calls so that concurrent traffic (background
	// indexing next to a user ask) still reads as request/response pairs.
	exchange atomic.Uint64
}

func (t *debugTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A request body is a single-use stream: read it once, then hand a fresh
	// reader back so the real transport still gets the payload.
	var reqBody []byte
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(body))
		if err != nil {
			t.log.Warn("ollama debug: cannot read request body",
				zap.String("endpoint", req.URL.Path), zap.Error(err))
		} else {
			reqBody = body
		}
	}

	fields := []zap.Field{
		zap.Uint64("exchange", t.exchange.Add(1)),
		zap.String("endpoint", req.URL.Path),
		zap.String("model", modelOf(reqBody)),
		zap.String("request", logLine(reqBody, t.maxBody)),
	}

	start := time.Now()
	resp, err := t.base.RoundTrip(req)
	fields = append(fields, zap.Duration("duration", time.Since(start)))
	if err != nil {
		// Connection refused / deadline: the dumped request is exactly the
		// evidence wanted, so log it even without a response.
		t.log.Debug("ollama request failed", fields...)
		return resp, err
	}

	// Same restore-the-stream trick on the way back: the caller must still be
	// able to decode the response.
	respBody, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(respBody))

	fields = append(fields,
		zap.Int("status", resp.StatusCode),
		zap.Int("request_bytes", len(reqBody)),
		zap.Int("response_bytes", len(respBody)),
		zap.String("response", logLine(respBody, t.maxBody)),
	)
	if readErr != nil {
		fields = append(fields, zap.NamedError("read_response_body", readErr))
	}

	// Error responses are the interesting ones: raise them to a warning so
	// they survive LOG_LEVEL=info.
	logf := t.log.Debug
	if resp.StatusCode >= http.StatusBadRequest {
		logf = t.log.Warn
	}
	logf("ollama exchange", fields...)
	return resp, nil
}


// modelOf pulls the "model" field out of a JSON request body so the log line
// names the model without opening the whole payload. Empty for anything
// unparsable — the body is logged in full regardless.
func modelOf(body []byte) string {
	var probe struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return ""
	}
	return probe.Model
}

// logLine renders a body as one log line, cut to max bytes (0 = no cut).
//
// JSON bodies from Ollama already carry escaped newlines, but a plain-text
// error page would not, and a raw newline splits one zap entry into several
// lines that `docker compose logs` can no longer grep as a unit.
func logLine(b []byte, max int) string {
	return strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(string(clampBody(b, max)))
}

// clampBody returns b when it fits the cap, otherwise a prefix ending on a
// UTF-8 boundary plus a marker carrying the original size. Cutting mid-rune
// would put invalid UTF-8 into the log entry.
func clampBody(b []byte, max int) []byte {
	if max <= 0 || len(b) <= max {
		return b
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return append(b[:cut:cut], fmt.Sprintf("... [truncated, %d bytes total]", len(b))...)
}
