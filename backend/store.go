package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Todo is the API and storage model.
type Todo struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Completed bool      `json:"completed"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

var errNotFound = errors.New("not found")

// Store is what the HTTP layer needs; the Postgres implementation is below and
// an in-memory one is used in tests.
type Store interface {
	Ready(ctx context.Context) error
	List(ctx context.Context) ([]Todo, error)
	Create(ctx context.Context, title string) (Todo, error)
	Update(ctx context.Context, id int64, title *string, completed *bool) (Todo, error)
	Delete(ctx context.Context, id int64) error
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS todos (
    id          SERIAL PRIMARY KEY,
    title       VARCHAR(500) NOT NULL,
    completed   BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW()
)`

const todoCols = `id, title, completed, created_at, updated_at`

type pgStore struct {
	pool *pgxpool.Pool

	schemaMu    sync.Mutex
	schemaReady bool
}

func newPGStore(ctx context.Context, cfg config) (*pgStore, error) {
	// No user/password in the DSN: they are injected per connection below.
	dsn := fmt.Sprintf("host=%s port=%d dbname=%s sslmode=%s connect_timeout=5 application_name=todo-backend",
		cfg.DBHost, cfg.DBPort, cfg.DBName, cfg.DBSSLMode)

	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	pc.MinConns = cfg.PoolMin
	pc.MaxConns = cfg.PoolMax
	// Recycle connections so rotated credentials are exercised regularly.
	pc.MaxConnLifetime = 30 * time.Minute
	pc.MaxConnIdleTime = 5 * time.Minute

	// Re-read the Secret Store files for EVERY new connection. Existing
	// sessions stay valid after a rotation; new ones use the new password.
	secretsDir := cfg.SecretsDir
	pc.BeforeConnect = func(_ context.Context, cc *pgx.ConnConfig) error {
		creds, src, err := loadCredentials(secretsDir)
		if err != nil {
			return err
		}
		cc.User = creds.User
		cc.Password = creds.Password
		slog.Debug("opening db connection", "user", creds.User, "source", src)
		return nil
	}

	// pgxpool connects lazily, so the service starts even if the DB is not up
	// yet; /readyz reports not-ready until it is.
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	return &pgStore{pool: pool}, nil
}

func (s *pgStore) Close() { s.pool.Close() }

func (s *pgStore) ensureSchema(ctx context.Context) error {
	s.schemaMu.Lock()
	defer s.schemaMu.Unlock()
	if s.schemaReady {
		return nil
	}
	if _, err := s.pool.Exec(ctx, schemaSQL); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	s.schemaReady = true
	slog.Info("database schema ready")
	return nil
}

func (s *pgStore) Ready(ctx context.Context) error {
	if err := s.pool.Ping(ctx); err != nil {
		return err
	}
	return s.ensureSchema(ctx)
}

func (s *pgStore) List(ctx context.Context) ([]Todo, error) {
	if err := s.ensureSchema(ctx); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT `+todoCols+` FROM todos ORDER BY completed, created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	todos := []Todo{}
	for rows.Next() {
		var t Todo
		if err := rows.Scan(&t.ID, &t.Title, &t.Completed, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		todos = append(todos, t)
	}
	return todos, rows.Err()
}

func (s *pgStore) Create(ctx context.Context, title string) (Todo, error) {
	if err := s.ensureSchema(ctx); err != nil {
		return Todo{}, err
	}
	var t Todo
	err := s.pool.QueryRow(ctx,
		`INSERT INTO todos (title) VALUES ($1) RETURNING `+todoCols, title).
		Scan(&t.ID, &t.Title, &t.Completed, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (s *pgStore) Update(ctx context.Context, id int64, title *string, completed *bool) (Todo, error) {
	if err := s.ensureSchema(ctx); err != nil {
		return Todo{}, err
	}
	// nil pointers are sent as NULL, so COALESCE keeps the existing value.
	var t Todo
	err := s.pool.QueryRow(ctx,
		`UPDATE todos
		    SET title      = COALESCE($1, title),
		        completed  = COALESCE($2, completed),
		        updated_at = NOW()
		  WHERE id = $3
		RETURNING `+todoCols, title, completed, id).
		Scan(&t.ID, &t.Title, &t.Completed, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Todo{}, errNotFound
	}
	return t, err
}

func (s *pgStore) Delete(ctx context.Context, id int64) error {
	if err := s.ensureSchema(ctx); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM todos WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return nil
}
