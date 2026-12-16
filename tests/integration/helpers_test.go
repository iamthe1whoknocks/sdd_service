//go:build integration

package integration

import (
	"context"
	"testing"

	"vulnrag/internal/rag"
	"vulnrag/internal/repository"

	"go.uber.org/zap"
)

// newRepository builds the real repository over the shared pool.
func newRepository() *repository.DB {
	return repository.New(testPool)
}

// newEngine builds the real RAG engine over the real repository, pointing the
// Ollama client at the in-process stub. Production and test pipelines therefore
// differ only in the Ollama endpoint.
func newEngine(t *testing.T, stub *ollamaStub) *rag.Engine {
	t.Helper()
	ollama := rag.NewOllamaClient()
	ollama.BaseURL = stub.server.URL
	return rag.NewEngine(repository.New(testPool), ollama, zap.NewNop())
}

// truncateDocuments removes all documents; the cascade clears chunks and
// embeddings, giving every test a clean knowledge base.
func truncateDocuments(t *testing.T) {
	t.Helper()
	if _, err := testPool.Exec(context.Background(),
		"TRUNCATE documents RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate documents: %v", err)
	}
}

// countRows returns the number of rows in a table. table is a test-controlled
// constant, never user input, so the interpolation is safe.
func countRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(),
		"SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}
