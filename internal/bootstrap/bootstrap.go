// Package bootstrap contains the service startup logic that used to live in
// cmd/server/main.go: indexing the vulnerability list into the knowledge base
// and verifying that the embedding model matches the database schema.
//
// The code is separated from package main because main cannot be imported, so
// its logic could not be exercised by the integration tests in tests/integration.
// Behaviour is unchanged; only the vullist path became a parameter.
package bootstrap

import (
	"context"
	"fmt"
	"os"
	"time"

	"vulnrag/internal/rag"
	"vulnrag/internal/vulnlist"

	"go.uber.org/zap"
)

// DefaultVullistPath is where the service looks for the vulnerability list
// shipped alongside it. Tests override it with a small fixture.
const DefaultVullistPath = "vullist.xlsx"

// maxIndexedRows caps how many rows are indexed per start.
const maxIndexedRows = 1000

// InitVulnlist reads the vulnerability Excel file at path, parses it and
// upserts every row as a document. The operation is idempotent: repeated starts
// do not create duplicates (see rag.Engine.UpsertDocumentWithChunks).
func InitVulnlist(ctx context.Context, engine *rag.Engine, path string, logger *zap.Logger) error {
	// Step 1: Read the Excel file from disk. The vullist.xlsx is shipped
	// alongside the service, so no network access is required at startup.
	logger.Info("reading vullist from file", zap.String("path", path))

	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read vullist %q: %w", path, err)
	}
	logger.Info("vullist read", zap.String("path", path), zap.Int("size_bytes", len(data)))

	// Step 2: Parse the Excel file
	rows, err := vulnlist.Parse(data)
	if err != nil {
		return fmt.Errorf("parse vullist: %w", err)
	}
	logger.Info("vullist parsed", zap.Int("rows", len(rows)))

	if len(rows) == 0 {
		return fmt.Errorf("vullist contains no data rows")
	}

	// Step 3: Upsert each row as a document (idempotent — no duplicates on
	// repeated starts).
	//
	// Counters are keyed by upsertOutcome so the summary reflects the actual
	// amount of work:
	//   indexed   — new document, embeddings generated and inserted
	//   updated   — existing document with changed content, re-embedded
	//   unchanged — existing document with identical content, Ollama untouched
	//   skipped   — rows that were not indexed at all (empty title, error)
	limitedRows := rows
	if len(limitedRows) > maxIndexedRows {
		limitedRows = limitedRows[:maxIndexedRows]
	}
	counts := map[string]int{"indexed": 0, "updated": 0, "unchanged": 0, "skipped": 0}
	for i, row := range limitedRows {
		title := vulnlist.ToDocumentTitle(row)
		if title == "" {
			logger.Debug("skipping row with empty title", zap.Int("row", i+1))
			counts["skipped"]++
			continue
		}

		content := vulnlist.ToCard(row)
		res, err := engine.UpsertDocumentWithChunks(ctx, title, content)
		if err != nil {
			logger.Error("upserting row failed",
				zap.Int("row", i+1),
				zap.String("title", title),
				zap.Error(err),
			)
			counts["skipped"]++
			continue
		}

		outcome := upsertOutcome(res)
		counts[outcome]++
		logger.Debug("row upserted",
			zap.Int("row", i+1),
			zap.String("title", title),
			zap.String("outcome", outcome),
			zap.String("doc_id", res.DocID),
			zap.String("content", content),
		)
	}

	logger.Info("vullist indexing completed",
		zap.Int("total", len(limitedRows)),
		zap.Int("indexed", counts["indexed"]),
		zap.Int("updated", counts["updated"]),
		zap.Int("unchanged", counts["unchanged"]),
		zap.Int("skipped", counts["skipped"]),
	)

	return nil
}

// VerifyEmbeddingDimension generates a test embedding and checks that its
// length matches the expected dimension. This ensures the configured Ollama
// embedding model is compatible with the vector(N) column in the database.
func VerifyEmbeddingDimension(ctx context.Context, client *rag.OllamaClient, expectedDim int, log *zap.Logger) error {
	log.Info("verifying embedding model dimension", zap.String("model", client.EmbedModel), zap.Int("expected_dim", expectedDim))

	// Use a context with a short timeout so a hung Ollama call doesn't block startup.
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	emb, err := client.GenerateEmbedding(checkCtx, "dimension check probe")
	if err != nil {
		return fmt.Errorf("generate probe embedding: %w", err)
	}

	actualDim := len(emb)
	if actualDim != expectedDim {
		return fmt.Errorf("embedding dimension mismatch: model %q returned %d, expected %d — update vector(%d) in migrations or change EMBED_MODEL",
			client.EmbedModel, actualDim, expectedDim, actualDim)
	}

	log.Info("embedding dimension verified", zap.Int("dimension", actualDim))
	return nil
}

// upsertOutcome counts statistics about InitVulnlist work.
func upsertOutcome(res rag.UpsertResult) string {
	switch {
	case res.Unchanged:
		return "unchanged"
	case res.Created:
		return "indexed"
	default:
		return "updated"
	}
}
