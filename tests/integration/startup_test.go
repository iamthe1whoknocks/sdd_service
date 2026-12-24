//go:build integration

package integration

import (
	"context"
	"os"
	"strings"
	"testing"

	"vulnrag/internal/bootstrap"
	"vulnrag/internal/rag"
	"vulnrag/internal/vulnlist"

	"go.uber.org/zap"
)

// shortVullistPath points at the small fixture used by the vulnlist unit tests
// (3 records: BDU:2014-00001..00003). Tests run with the package directory
// (tests/integration) as their working directory, so the path is relative to it.
const shortVullistPath = "../../internal/vulnlist/vullist-short.xlsx"

// shortVullistDocCount returns how many rows of the fixture InitVulnlist will
// actually index, mirroring its own rule: a row is skipped when its document
// title (the vulnerability ID) is empty. Deriving the number from the fixture
// keeps the test correct if the fixture changes.
func shortVullistDocCount(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(shortVullistPath)
	if err != nil {
		t.Fatalf("read %s: %v", shortVullistPath, err)
	}
	rows, err := vulnlist.Parse(data)
	if err != nil {
		t.Fatalf("parse %s: %v", shortVullistPath, err)
	}
	n := 0
	for _, r := range rows {
		if vulnlist.ToDocumentTitle(r) != "" {
			n++
		}
	}
	if n == 0 {
		t.Fatalf("fixture %s has no indexable rows", shortVullistPath)
	}
	return n
}

// TestInitVulnlistIndexesShortFile exercises the real startup indexing path from
// cmd/server/main.go (now bootstrap.InitVulnlist): read the Excel file, parse
// it, embed every row through the Ollama stub and persist documents, chunks and
// embeddings into the real PostgreSQL+pgvector.
func TestInitVulnlistIndexesShortFile(t *testing.T) {
	truncateDocuments(t)
	stub := startOllamaStub(t)
	engine := newEngine(t, stub)
	want := shortVullistDocCount(t)

	if err := bootstrap.InitVulnlist(context.Background(), engine, shortVullistPath, zap.NewNop()); err != nil {
		t.Fatalf("InitVulnlist: %v", err)
	}

	if n := countRows(t, "documents"); n != want {
		t.Errorf("documents = %d, want %d", n, want)
	}
	if chunks := countRows(t, "chunks"); chunks < want {
		t.Errorf("chunks = %d, want at least %d", chunks, want)
	}
	if emb := countRows(t, "embeddings"); emb == 0 {
		t.Error("embeddings = 0, want one per chunk")
	}
	if stub.embedCalls.Load() == 0 {
		t.Error("expected the embedding endpoint to be called while indexing")
	}

	// The indexed rows must be retrievable through the real vector search.
	results, err := newRepository().SearchSimilar(context.Background(), constantEmbedding(), 5, 0.5)
	if err != nil {
		t.Fatalf("SearchSimilar: %v", err)
	}
	if len(results) != want {
		t.Fatalf("SearchSimilar returned %d results, want %d", len(results), want)
	}
	found := false
	for _, r := range results {
		if r.Title == "BDU:2014-00001" {
			found = true
		}
	}
	if !found {
		t.Errorf("indexed titles do not include BDU:2014-00001: %+v", results)
	}
}

// TestInitVulnlistIsIdempotent pins the startup contract: a second run over
// unchanged content must not touch Ollama at all (the Unchanged branch of
// UpsertDocumentWithChunks) and must not create duplicate documents.
func TestInitVulnlistIsIdempotent(t *testing.T) {
	truncateDocuments(t)
	stub := startOllamaStub(t)
	engine := newEngine(t, stub)
	ctx := context.Background()
	want := shortVullistDocCount(t)

	if err := bootstrap.InitVulnlist(ctx, engine, shortVullistPath, zap.NewNop()); err != nil {
		t.Fatalf("first InitVulnlist: %v", err)
	}
	afterFirst := stub.embedCalls.Load()
	if afterFirst == 0 {
		t.Fatal("first run did not call Ollama")
	}

	if err := bootstrap.InitVulnlist(ctx, engine, shortVullistPath, zap.NewNop()); err != nil {
		t.Fatalf("second InitVulnlist: %v", err)
	}
	if got := stub.embedCalls.Load(); got != afterFirst {
		t.Errorf("second run called Ollama %d extra times, want 0 (content unchanged)", got-afterFirst)
	}
	if n := countRows(t, "documents"); n != want {
		t.Errorf("documents = %d after re-index, want %d (no duplicates)", n, want)
	}
	if chunks, emb := countRows(t, "chunks"), countRows(t, "embeddings"); chunks != emb {
		t.Errorf("chunks = %d, embeddings = %d, want equal", chunks, emb)
	}
}

// TestVerifyEmbeddingDimensionAgainstStub checks the startup probe through the
// real OllamaClient HTTP path: a matching dimension passes, a mismatch fails
// and names both dimensions in the error.
func TestVerifyEmbeddingDimensionAgainstStub(t *testing.T) {
	t.Run("matching dimension passes", func(t *testing.T) {
		stub := startOllamaStub(t)
		client := rag.NewOllamaClient()
		client.BaseURL = stub.server.URL

		if err := bootstrap.VerifyEmbeddingDimension(context.Background(), client, embeddingDim, zap.NewNop()); err != nil {
			t.Fatalf("VerifyEmbeddingDimension = %v, want nil", err)
		}
	})

	t.Run("mismatch fails", func(t *testing.T) {
		stub := startOllamaStubDim(t, 2)
		client := rag.NewOllamaClient()
		client.BaseURL = stub.server.URL

		err := bootstrap.VerifyEmbeddingDimension(context.Background(), client, embeddingDim, zap.NewNop())
		if err == nil {
			t.Fatal("VerifyEmbeddingDimension accepted a 2-dim model for a 768-dim column")
		}
		for _, want := range []string{"2", "768"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not mention %q", err, want)
			}
		}
	})
}
