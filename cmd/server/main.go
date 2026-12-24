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
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"vulnrag/internal/bootstrap"
	"vulnrag/internal/config"
	"vulnrag/internal/handler"
	"vulnrag/internal/logger"
	"vulnrag/internal/rag"
	"vulnrag/internal/repository"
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
	if err := bootstrap.VerifyEmbeddingDimension(context.Background(), ollama, 768, zapLogger); err != nil {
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
		if err := bootstrap.InitVulnlist(initCtx, engine, bootstrap.DefaultVullistPath, zapLogger); err != nil {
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
