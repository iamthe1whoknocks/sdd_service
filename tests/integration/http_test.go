//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"vulnrag/internal/handler"

	"go.uber.org/zap"
)

// log4jDoc is the document seeded through the API to give the knowledge base
// something relevant to retrieve.
const log4jDoc = `{"title":"CVE-2021-44228","content":"Apache Log4j2 version 2.0-beta9 through 2.15.0 allows JNDI lookups from log messages, enabling remote code execution. Known as Log4Shell."}`

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// newTestServer wires the real router, handlers and engine (with the Ollama
// stub) behind an httptest server, so tests speak real HTTP.
func newTestServer(t *testing.T, stub *ollamaStub) *httptest.Server {
	t.Helper()
	log := zap.NewNop()
	engine := newEngine(t, stub)
	api := &handler.Server{
		AskHandler:       handler.NewAskHandler(engine, log),
		DocumentsHandler: handler.NewDocumentsHandler(engine, log),
	}
	e := handler.NewRouter(api, handler.RouterConfig{
		AskTimeout:       60 * time.Second,
		DocumentsTimeout: 300 * time.Second,
	}, log)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	return srv
}

func doRequest(t *testing.T, method, url, body string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, url, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s: %v", method, url, err)
	}
	return resp.StatusCode, b
}

func unmarshalObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("invalid JSON response: %v (body=%s)", err, body)
	}
	return parsed
}

func TestHealth(t *testing.T) {
	srv := newTestServer(t, startOllamaStub(t))

	status, body := doRequest(t, http.MethodGet, srv.URL+"/health", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", status, body)
	}
	if resp := unmarshalObject(t, body); resp["status"] != "ok" {
		t.Errorf(`status field = %v, want "ok"`, resp["status"])
	}
}

// TestDocumentsThenAsk exercises the whole pipeline end to end: index a document
// through POST /api/v1/documents, then retrieve it through POST /api/v1/ask.
func TestDocumentsThenAsk(t *testing.T) {
	truncateDocuments(t)
	stub := startOllamaStub(t)
	srv := newTestServer(t, stub)

	status, body := doRequest(t, http.MethodPost, srv.URL+"/api/v1/documents", log4jDoc)
	if status != http.StatusOK {
		t.Fatalf("documents status = %d, want 200 (body=%s)", status, body)
	}
	doc := unmarshalObject(t, body)
	docID, _ := doc["document_id"].(string)
	if !uuidRe.MatchString(docID) {
		t.Errorf("document_id = %q, not a UUID", docID)
	}
	if indexed, _ := doc["indexed"].(bool); !indexed {
		t.Errorf("indexed = %v, want true", doc["indexed"])
	}
	if stub.embedCalls.Load() == 0 {
		t.Error("expected the embedding endpoint to be called when indexing")
	}

	status, body = doRequest(t, http.MethodPost, srv.URL+"/api/v1/ask", `{"question":"что такое Log4Shell?"}`)
	if status != http.StatusOK {
		t.Fatalf("ask status = %d, want 200 (body=%s)", status, body)
	}
	resp := unmarshalObject(t, body)
	answer, _ := resp["answer"].(string)
	if !strings.Contains(strings.ToLower(answer), "log4") {
		t.Errorf("answer does not mention Log4Shell: %q", answer)
	}
	sources, ok := resp["sources"].([]any)
	if !ok {
		t.Fatalf("sources not an array: %v", resp["sources"])
	}
	if len(sources) < 1 || len(sources) > 5 {
		t.Fatalf("sources = %d, want 1..5", len(sources))
	}
	for i, src := range sources {
		sm, ok := src.(map[string]any)
		if !ok {
			t.Fatalf("source %d not an object: %v", i, src)
		}
		if _, ok := sm["title"]; !ok {
			t.Errorf("source %d missing title", i)
		}
		if _, ok := sm["snippet"]; !ok {
			t.Errorf("source %d missing snippet", i)
		}
	}
	if stub.genCalls.Load() == 0 {
		t.Error("expected the LLM to be called for a question with relevant sources")
	}
}

// TestValidation checks the client-error paths through the real middleware
// pipeline (validation, BodyLimit, JSON binding).
func TestValidation(t *testing.T) {
	srv := newTestServer(t, startOllamaStub(t))

	cases := []struct {
		name string
		path string
		body string
		want int
	}{
		{"empty question", "/api/v1/ask", `{"question":""}`, http.StatusUnprocessableEntity},
		{"empty title", "/api/v1/documents", `{"title":"","content":"x"}`, http.StatusUnprocessableEntity},
		{"content over 1 MiB", "/api/v1/documents", `{"title":"t","content":"` + strings.Repeat("a", 2*1024*1024) + `"}`, http.StatusRequestEntityTooLarge},
		{"malformed JSON", "/api/v1/ask", `{broken`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := doRequest(t, http.MethodPost, srv.URL+tc.path, tc.body)
			if status != tc.want {
				t.Fatalf("status = %d, want %d (body=%s)", status, tc.want, body)
			}
			if _, ok := unmarshalObject(t, body)["error"]; !ok {
				t.Errorf("error wrapper missing in body: %s", body)
			}
		})
	}
}

// TestAskNoRelevantData checks the branch that skips the LLM entirely: with an
// empty knowledge base the engine returns a fixed answer without calling
// /api/generate.
func TestAskNoRelevantData(t *testing.T) {
	truncateDocuments(t)
	stub := startOllamaStub(t)
	srv := newTestServer(t, stub)

	status, body := doRequest(t, http.MethodPost, srv.URL+"/api/v1/ask", `{"question":"рецепт блинов"}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", status, body)
	}
	resp := unmarshalObject(t, body)
	if resp["answer"] != "Релевантных данных в базе знаний не найдено." {
		t.Errorf("answer = %v, want the no-relevant-data message", resp["answer"])
	}
	if sources, ok := resp["sources"].([]any); !ok || len(sources) != 0 {
		t.Errorf("sources = %v, want an empty list", resp["sources"])
	}
	if got := stub.genCalls.Load(); got != 0 {
		t.Errorf("LLM called %d times with an empty knowledge base, want 0", got)
	}
}
