//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// embeddingDim matches vector(768) in migrations/0001_init.up.sql and the
// 768-dim embedding model configured in docker-compose.yml.
const embeddingDim = 768

// stubAnswer is the fixed text the stubbed LLM returns for every prompt.
const stubAnswer = "Log4Shell is a critical RCE vulnerability in Apache Log4j2 (CVE-2021-44228)."

// ollamaStub is an in-process stand-in for the Ollama HTTP API. It returns the
// same constant embedding for every input, so cosine similarity between any
// query and any stored document is exactly 1 — retrieval becomes deterministic
// without a real model.
type ollamaStub struct {
	server     *httptest.Server
	embedCalls atomic.Int32 // /api/embeddings and /api/embed calls
	genCalls   atomic.Int32 // /api/generate calls
}

// startOllamaStub starts the stub with the production embedding dimension
// (768) and registers its shutdown with t.Cleanup.
func startOllamaStub(t *testing.T) *ollamaStub {
	t.Helper()
	return startOllamaStubDim(t, embeddingDim)
}

// startOllamaStubDim starts the stub returning embeddings of the given
// dimension. A non-default dimension lets tests exercise the startup probe
// (bootstrap.VerifyEmbeddingDimension) that rejects a model whose vector size
// does not match the vector(N) column.
func startOllamaStubDim(t *testing.T, dim int) *ollamaStub {
	t.Helper()
	s := &ollamaStub{}

	mux := http.NewServeMux()
	// Single embedding: used for the question in Engine.Ask and for the
	// startup dimension probe.
	mux.HandleFunc("/api/embeddings", func(w http.ResponseWriter, _ *http.Request) {
		s.embedCalls.Add(1)
		writeJSON(w, map[string]any{"embedding": constantEmbeddingDim(dim)})
	})
	// Batch embeddings: used when indexing a document.
	mux.HandleFunc("/api/embed", func(w http.ResponseWriter, r *http.Request) {
		s.embedCalls.Add(1)
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		embeddings := make([][]float32, len(req.Input))
		for i := range embeddings {
			embeddings[i] = constantEmbeddingDim(dim)
		}
		writeJSON(w, map[string]any{"embeddings": embeddings})
	})
	// Answer generation: returns one JSON object (Stream=false).
	mux.HandleFunc("/api/generate", func(w http.ResponseWriter, _ *http.Request) {
		s.genCalls.Add(1)
		writeJSON(w, map[string]any{"response": stubAnswer})
	})

	s.server = httptest.NewServer(mux)
	t.Cleanup(s.server.Close)
	return s
}

// constantEmbedding returns the production-sized (768) non-zero vector used
// across the integration tests; it matches the vector(768) column.
func constantEmbedding() []float32 {
	return constantEmbeddingDim(embeddingDim)
}

// constantEmbeddingDim returns the same non-zero vector on every call, with the
// requested length.
func constantEmbeddingDim(dim int) []float32 {
	v := make([]float32, dim)
	for i := range v {
		v[i] = 0.1
	}
	return v
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
