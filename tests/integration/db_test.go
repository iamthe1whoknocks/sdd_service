//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"
)

// TestMigrationsRollBackAndReapply verifies that the golang-migrate files can be
// rolled back and re-applied against a live PostgreSQL+pgvector, i.e. they are
// valid and correctly ordered.
func TestMigrationsRollBackAndReapply(t *testing.T) {
	ctx := context.Background()

	if err := applyDownMigrations(ctx, testPool); err != nil {
		t.Fatalf("down migrations: %v", err)
	}
	if tableExists(t, "documents") {
		t.Fatal("documents table still exists after down migrations")
	}

	if err := applyUpMigrations(ctx, testPool); err != nil {
		t.Fatalf("up migrations after rollback: %v", err)
	}
	for _, tbl := range []string{"documents", "chunks", "embeddings"} {
		if !tableExists(t, tbl) {
			t.Errorf("table %q missing after up migrations", tbl)
		}
	}
}

func tableExists(t *testing.T, name string) bool {
	t.Helper()
	var exists bool
	if err := testPool.QueryRow(context.Background(),
		`SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = current_schema() AND table_name = $1
		)`, name).Scan(&exists); err != nil {
		t.Fatalf("check table %q: %v", name, err)
	}
	return exists
}

// TestCreateDocumentAndSearch is the regression guard for the pgvector literal
// format: the []float32 must reach the vector column as "[...]", otherwise the
// insert fails with SQLSTATE 22P02 — a bug a unit test with a fake tx cannot see.
func TestCreateDocumentAndSearch(t *testing.T) {
	truncateDocuments(t)
	repo := newRepository()
	ctx := context.Background()

	id, err := repo.CreateDocumentWithChunks(ctx,
		"CVE-2021-44228",
		"Apache Log4j2 JNDI lookup remote code execution (Log4Shell)",
		[]string{"Apache Log4j2 JNDI lookup remote code execution (Log4Shell)"},
		[][]float32{constantEmbedding()},
	)
	if err != nil {
		t.Fatalf("CreateDocumentWithChunks: %v", err)
	}
	if id == "" {
		t.Fatal("empty document id")
	}

	results, err := repo.SearchSimilar(ctx, constantEmbedding(), 5, 0.5)
	if err != nil {
		t.Fatalf("SearchSimilar: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("SearchSimilar returned %d results, want 1", len(results))
	}
	if results[0].Title != "CVE-2021-44228" {
		t.Errorf("title = %q, want CVE-2021-44228", results[0].Title)
	}
	if results[0].Score < 0.99 {
		t.Errorf("score = %v, want ~1.0 for identical vectors", results[0].Score)
	}
}

// TestUpsertIsIdempotent pins the ON CONFLICT (title) behaviour: a second upsert
// with the same title updates in place (no duplicate document, no stale chunks).
func TestUpsertIsIdempotent(t *testing.T) {
	truncateDocuments(t)
	repo := newRepository()
	ctx := context.Background()

	id1, created1, err := repo.UpsertDocumentWithChunks(ctx, "same-title", "v1",
		[]string{"v1"}, [][]float32{constantEmbedding()})
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if !created1 {
		t.Error("first upsert should insert (created=true)")
	}

	id2, created2, err := repo.UpsertDocumentWithChunks(ctx, "same-title", "v2",
		[]string{"v2"}, [][]float32{constantEmbedding()})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if created2 {
		t.Error("second upsert should update (created=false)")
	}
	if id1 != id2 {
		t.Errorf("document id changed across upsert: %s -> %s", id1, id2)
	}
	if n := countRows(t, "documents"); n != 1 {
		t.Errorf("documents = %d, want 1", n)
	}
	if n := countRows(t, "chunks"); n != 1 {
		t.Errorf("chunks = %d, want 1 (old chunks replaced)", n)
	}
	if n := countRows(t, "embeddings"); n != 1 {
		t.Errorf("embeddings = %d, want 1 (old embeddings replaced)", n)
	}
}

// TestCascadeDelete checks ON DELETE CASCADE from documents to chunks/embeddings.
func TestCascadeDelete(t *testing.T) {
	truncateDocuments(t)
	repo := newRepository()
	ctx := context.Background()

	id, err := repo.CreateDocumentWithChunks(ctx, "cascade", "content",
		[]string{"content"}, [][]float32{constantEmbedding()})
	if err != nil {
		t.Fatalf("CreateDocumentWithChunks: %v", err)
	}
	if n := countRows(t, "chunks"); n != 1 {
		t.Fatalf("chunks = %d before delete, want 1", n)
	}

	if _, err := testPool.Exec(ctx, "DELETE FROM documents WHERE id = $1", id); err != nil {
		t.Fatalf("delete document: %v", err)
	}
	if n := countRows(t, "chunks"); n != 0 {
		t.Errorf("chunks = %d after delete, want 0 (cascade)", n)
	}
	if n := countRows(t, "embeddings"); n != 0 {
		t.Errorf("embeddings = %d after delete, want 0 (cascade)", n)
	}
}

// TestContentSizeConstraint checks the CHECK (octet_length(content) <= 1 MiB).
func TestContentSizeConstraint(t *testing.T) {
	truncateDocuments(t)
	repo := newRepository()

	tooBig := strings.Repeat("a", 1048576+1) // 1 MiB + 1 byte
	if _, err := repo.CreateDocument(context.Background(), "too-big", tooBig); err == nil {
		t.Fatal("expected the 1 MiB content constraint to reject 1 MiB + 1 byte")
	}
}

// TestEmbeddingDimensionConstraint checks that the vector(768) column rejects a
// wrong-dimension embedding instead of storing a malformed vector.
func TestEmbeddingDimensionConstraint(t *testing.T) {
	truncateDocuments(t)
	repo := newRepository()

	_, err := repo.CreateDocumentWithChunks(context.Background(), "wrong-dim", "content",
		[]string{"content"}, [][]float32{{0.1, 0.2, 0.3}}) // 3-dim, column is vector(768)
	if err == nil {
		t.Fatal("expected vector(768) to reject a 3-dimensional embedding")
	}
}
