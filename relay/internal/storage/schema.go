package storage

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/psam21/ns/relay/internal/logger"
	"go.uber.org/zap"
)

//go:embed schema.sql
var schemaDDL string

// CreateDatabaseIfNotExists creates the specified database if it doesn't exist
func (db *DB) CreateDatabaseIfNotExists(ctx context.Context, dbName string) error {
	if !db.isConnected() {
		return fmt.Errorf("database is not connected")
	}

	logger.Info("Checking if database exists...", zap.String("database", dbName))

	// Check if database exists
	var exists bool
	err := db.Pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`,
		dbName).Scan(&exists)

	if err != nil {
		return fmt.Errorf("failed to check if database exists: %w", err)
	}

	if !exists {
		// Create database
		logger.Info("Creating database...", zap.String("database", dbName))
		_, err = db.Pool.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize())
		if err != nil {
			return fmt.Errorf("failed to create database %s: %w", dbName, err)
		}
		logger.Info("✅ Database created successfully", zap.String("database", dbName))
	} else {
		logger.Info("✅ Database already exists", zap.String("database", dbName))
	}

	return nil
}

// InitializeSchema creates the necessary database and tables if they don't exist
func (db *DB) InitializeSchema(ctx context.Context) error {
	if !db.isConnected() {
		return fmt.Errorf("database is not connected")
	}

	logger.Info("Initializing database schema...")

	// Skip the base schema when upgrading an existing relay.
	// All DDL uses IF NOT EXISTS / CREATE OR REPLACE, so re-running is safe
	// but slow (~2min on 60K+ rows due to index existence checks).
	var tableExists bool
	if err := db.Pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'events')`,
	).Scan(&tableExists); err != nil {
		logger.Warn("Could not check for existing schema, running full DDL", zap.Error(err))
	} else if tableExists {
		if err := db.migrateTldrAdmission(ctx); err != nil {
			return err
		}
		logger.Info("✅ Existing database schema verified")
		return nil
	}

	// Split DDL into individual statements and execute each one.
	// pgx extended query protocol only supports single statements;
	// splitting avoids the need for simple protocol and handles
	// dollar-quoted function bodies correctly.
	statements := splitSQL(schemaDDL)
	for _, stmt := range statements {
		if _, err := db.Pool.Exec(ctx, stmt); err != nil {
			logger.Error("Failed to execute schema statement", zap.Error(err), zap.String("sql", stmt[:min(len(stmt), 80)]))
			return fmt.Errorf("failed to initialize database schema: %w", err)
		}
	}

	if err := db.migrateTldrAdmission(ctx); err != nil {
		return err
	}

	logger.Info("✅ Database schema initialized successfully")
	return nil
}

func (db *DB) migrateTldrAdmission(ctx context.Context) error {
	// Even ADD COLUMN IF NOT EXISTS takes an exclusive table lock. Check the
	// catalog first and release the ALTER lock before scanning old deletions.
	var hasAdmissionTime bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'events'
		  AND column_name = 'admitted_at')`).Scan(&hasAdmissionTime); err != nil {
		return fmt.Errorf("failed to inspect event admission column: %w", err)
	}
	if !hasAdmissionTime {
		if _, err := db.Pool.Exec(ctx, `ALTER TABLE events ADD COLUMN IF NOT EXISTS admitted_at TIMESTAMPTZ NULL`); err != nil {
			return fmt.Errorf("failed to add event admission timestamp: %w", err)
		}
	}

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin TLDR migration: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(context.Background()); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			db.recordError(fmt.Errorf("TLDR migration rollback failed: %w", rollbackErr))
		}
	}()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tldr-admission-migration-v1'))`); err != nil {
		return fmt.Errorf("failed to lock TLDR migration: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS event_deletions (
		event_id CHAR(64) NOT NULL,
		pubkey CHAR(64) NOT NULL,
		admitted_at TIMESTAMPTZ NULL,
		PRIMARY KEY (event_id, pubkey)
	)`); err != nil {
		return fmt.Errorf("failed to ensure durable deletion tombstones: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS relay_schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
	)`); err != nil {
		return fmt.Errorf("failed to ensure relay migration ledger: %w", err)
	}

	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM relay_schema_migrations WHERE version = 1)`).Scan(&applied); err != nil {
		return fmt.Errorf("failed to check TLDR migration version: %w", err)
	}
	var started time.Time
	if !applied {
		started = time.Now()
		// Historical requests are author-scoped; no admission timestamp can be inferred.
		if _, err := tx.Exec(ctx, `INSERT INTO event_deletions (event_id, pubkey)
			SELECT tag->>1, pubkey FROM events
			CROSS JOIN LATERAL jsonb_array_elements(
				CASE WHEN jsonb_typeof(tags) = 'array' THEN tags ELSE '[]'::jsonb END
			) AS tag
			WHERE kind = 5 AND tag->>0 = 'e' AND tag->>1 ~ '^[a-f0-9]{64}$'
			ON CONFLICT DO NOTHING`); err != nil {
			return fmt.Errorf("failed to preserve existing deletion requests: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO relay_schema_migrations (version) VALUES (1)`); err != nil {
			return fmt.Errorf("failed to record TLDR migration: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit TLDR migration: %w", err)
	}
	if !applied {
		logger.Info("Applied TLDR deletion tombstone migration",
			zap.Duration("duration", time.Since(started)))
	}
	return nil
}

// splitSQL splits a SQL script into individual statements, respecting
// dollar-quoted strings (e.g. $$ ... $$) so function bodies are not split.
func splitSQL(ddl string) []string {
	var stmts []string
	var cur strings.Builder
	inDollarQuote := false
	runes := []rune(ddl)

	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		// Detect $$ delimiter
		if ch == '$' && i+1 < len(runes) && runes[i+1] == '$' {
			cur.WriteRune(ch)
			cur.WriteRune(runes[i+1])
			i++
			inDollarQuote = !inDollarQuote
			continue
		}
		if ch == ';' && !inDollarQuote {
			s := strings.TrimSpace(cur.String())
			if s != "" {
				stmts = append(stmts, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteRune(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		stmts = append(stmts, s)
	}
	return stmts
}

// VerifySchema checks if all required tables exist
func (db *DB) VerifySchema(ctx context.Context) error {
	if !db.isConnected() {
		return fmt.Errorf("database is not connected")
	}

	requiredTables := []string{"events"}

	for _, table := range requiredTables {
		var exists bool
		err := db.Pool.QueryRow(ctx,
			`SELECT EXISTS (
				SELECT FROM information_schema.tables 
				WHERE table_schema = 'public' 
				AND table_name = $1
			)`, table).Scan(&exists)

		if err != nil {
			return fmt.Errorf("failed to check table %s: %w", table, err)
		}

		if !exists {
			return fmt.Errorf("required table %s does not exist", table)
		}

		logger.Debug("✅ Table exists", zap.String("table", table))
	}

	logger.Debug("✅ Database schema verification completed")
	return nil
}
