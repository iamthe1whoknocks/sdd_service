// Package main is the entry point of the VulnRAG HTTP API.
//
// The service is a RAG assistant for vulnerabilities built on top of:
// - Echo v4 for HTTP routing
// - PostgreSQL 16 + pgvector for storage and search
// - Ollama for embeddings and answer generation
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"vulnrag/internal/config"
	"vulnrag/internal/handler"
	"vulnrag/internal/logger"
	"vulnrag/internal/rag"
	"vulnrag/internal/repository"
	"vulnrag/internal/vulnlist"
)

func main() {
	// Initialize logger
	lvl, err := zapcore.ParseLevel(config.String("LOG_LEVEL", "debug"))
	if err != nil {
		lvl = zapcore.InfoLevel
	}
	zapLogger, err := logger.New(lvl)
	if err != nil {
		panic(err)
	}
	defer func() { _ = zapLogger.Sync() }()

	// Load configuration from environment
	port := config.String("PORT", "8080")
	dbURL := config.String("DATABASE_URL", "postgres://vulnrag:vulnrag@localhost:5432/vulnrag?sslmode=disable")

	// Initialize database connection pool
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		zapLogger.Fatal("unable to create connection pool", zap.Error(err))
	}
	defer pool.Close()

	// Wait for database to be ready
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		zapLogger.Fatal("unable to ping database", zap.Error(err))
	}
	zapLogger.Info("connected to database")

	// Initialize RAG components
	ollama := rag.NewOllamaClient()
	// Full LLM traffic dump (prompt in, answer out) for debugging the model
	// layer. Needs LOG_LEVEL=debug to be visible, see internal/rag/ollama_debug.go.
	if rag.DebugLogEnabled() {
		ollama.Debug(zapLogger)
		zapLogger.Info("ollama request/response logging enabled",
			zap.String("embed_model", ollama.EmbedModel),
			zap.String("llm_model", ollama.LLMModel),
		)
	}
	repo := repository.New(pool)
	engine := rag.NewEngine(repo, ollama, zapLogger)

	// Verify that the embedding model dimension matches the database schema.
	// This prevents silent failures when the configured model returns a
	// different vector size than vector(768) in the migrations.
	if err := verifyEmbeddingDimension(context.Background(), ollama, 768, zapLogger); err != nil {
		zapLogger.Fatal("embedding dimension mismatch", zap.Error(err))
	}

	// Build the router with a shared pipeline: global middleware + generated
	// route registration from api/openapi.yaml.
	api := &handler.Server{
		AskHandler:       handler.NewAskHandler(engine, zapLogger),
		DocumentsHandler: handler.NewDocumentsHandler(engine, zapLogger),
	}

	const askTimeout = 60 * time.Second
	const documentsTimeout = 300 * time.Second

	e := handler.NewRouter(api, handler.RouterConfig{
		AskTimeout:       askTimeout,
		DocumentsTimeout: documentsTimeout,
	}, zapLogger)

	// Start server. WriteTimeout must cover the longest route deadline
	// (/documents) plus a small margin for writing the timeout response, so
	// the deadline handled by middleware.Timeout always fires before the
	// connection is cut.
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           e,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      documentsTimeout + 5*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Index vullist in the background so the server becomes ready immediately.
	// A per-start timeout prevents a slow Ollama from
	// hanging the startup goroutine forever.
	go func() {
		initCtx, initCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer initCancel()
		if err := initVulnlist(initCtx, engine, zapLogger); err != nil {
			zapLogger.Warn("vullist indexing failed, service will continue without it", zap.Error(err))
		}
	}()

	go func() {
		zapLogger.Info("VulnRAG API listening", zap.String("port", port))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			zapLogger.Fatal("server error", zap.Error(err))
		}
	}()

	<-ctx.Done()
	zapLogger.Info("shutting down, waiting for active requests...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		zapLogger.Error("shutdown error", zap.Error(err))
	}
	zapLogger.Info("server stopped")
}

// upsertOutcome counts statistics about initVulnlist work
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

func initVulnlist(ctx context.Context, engine *rag.Engine, logger *zap.Logger) error {
	// Step 1: Read the Excel file from disk. The vullist.xlsx is shipped
	// alongside the service, so no network access is required at startup.
	const vullistPath = "vullist.xlsx"
	logger.Info("reading vullist from file", zap.String("path", vullistPath))

	data, err := os.ReadFile(vullistPath)
	if err != nil {
		return fmt.Errorf("read vullist %q: %w", vullistPath, err)
	}
	logger.Info("vullist read", zap.String("path", vullistPath), zap.Int("size_bytes", len(data)))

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

	// for testing purposes
	limitedRows := rows
	if len(limitedRows) > 1000 {
		limitedRows = limitedRows[:1000]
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

// verifyEmbeddingDimension generates a test embedding and checks that its
// length matches the expected dimension.  This ensures the configured Ollama
// embedding model is compatible with the vector(N) column in the database.
func verifyEmbeddingDimension(ctx context.Context, ollama *rag.OllamaClient, expectedDim int, log *zap.Logger) error {
	log.Info("verifying embedding model dimension", zap.String("model", ollama.EmbedModel), zap.Int("expected_dim", expectedDim))

	// Use context with a short timeout so a hung Ollama call doesn't block startup.
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	emb, err := ollama.GenerateEmbedding(checkCtx, "dimension check probe")
	if err != nil {
		return fmt.Errorf("generate probe embedding: %w", err)
	}

	actualDim := len(emb)
	if actualDim != expectedDim {
		return fmt.Errorf("embedding dimension mismatch: model %q returned %d, expected %d — update vector(%d) in migrations or change EMBED_MODEL",
			ollama.EmbedModel, actualDim, expectedDim, actualDim)
	}

	log.Info("embedding dimension verified", zap.Int("dimension", actualDim))
	return nil
}
