package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// memStore is an in-memory Store for handler tests (no database needed).
type memStore struct {
	mu     sync.Mutex
	nextID int64
	items  map[int64]Todo
}

func newMemStore() *memStore { return &memStore{nextID: 1, items: map[int64]Todo{}} }

func (m *memStore) Ready(context.Context) error { return nil }

func (m *memStore) List(context.Context) ([]Todo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Todo{}
	for _, t := range m.items {
		out = append(out, t)
	}
	return out, nil
}

func (m *memStore) Create(_ context.Context, title string) (Todo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	t := Todo{ID: m.nextID, Title: title, CreatedAt: now, UpdatedAt: now}
	m.items[t.ID] = t
	m.nextID++
	return t, nil
}

func (m *memStore) Update(_ context.Context, id int64, title *string, completed *bool) (Todo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.items[id]
	if !ok {
		return Todo{}, errNotFound
	}
	if title != nil {
		t.Title = *title
	}
	if completed != nil {
		t.Completed = *completed
	}
	t.UpdatedAt = time.Now()
	m.items[id] = t
	return t, nil
}

func (m *memStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; !ok {
		return errNotFound
	}
	delete(m.items, id)
	return nil
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestTodoLifecycle(t *testing.T) {
	h := newServer(newMemStore()).routes()

	cases := []struct {
		name, method, path, body string
		want                     int
	}{
		{"healthz", "GET", "/healthz", "", 200},
		{"readyz", "GET", "/readyz", "", 200},
		{"create empty title", "POST", "/api/todos", `{"title":"  "}`, 400},
		{"create bad json", "POST", "/api/todos", `{`, 400},
		{"create too long", "POST", "/api/todos", `{"title":"` + strings.Repeat("x", 501) + `"}`, 400},
		{"create ok", "POST", "/api/todos", `{"title":" buy milk "}`, 201},
		{"list", "GET", "/api/todos", "", 200},
		{"patch nothing", "PATCH", "/api/todos/1", `{}`, 400},
		{"patch wrong type", "PATCH", "/api/todos/1", `{"completed":"yes"}`, 400},
		{"patch ok", "PATCH", "/api/todos/1", `{"completed":true}`, 200},
		{"patch missing", "PATCH", "/api/todos/99", `{"completed":true}`, 404},
		{"patch non-numeric id", "PATCH", "/api/todos/abc", `{"completed":true}`, 404},
		{"delete ok", "DELETE", "/api/todos/1", "", 204},
		{"delete again", "DELETE", "/api/todos/1", "", 404},
		{"wrong method", "PUT", "/api/todos", "", 405},
	}
	for _, c := range cases {
		if rr := do(t, h, c.method, c.path, c.body); rr.Code != c.want {
			t.Errorf("%s: got %d want %d (body %s)", c.name, rr.Code, c.want, rr.Body.String())
		}
	}
}

func TestCreateTrimsTitle(t *testing.T) {
	h := newServer(newMemStore()).routes()
	rr := do(t, h, "POST", "/api/todos", `{"title":"  hello  "}`)
	var got Todo
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Title != "hello" {
		t.Fatalf("title = %q, want %q", got.Title, "hello")
	}
}

func TestLoadCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DB_USER", "")
	t.Setenv("DB_PASSWORD", "")

	if _, _, err := loadCredentials(dir); err == nil {
		t.Fatal("expected error with no files and no env")
	}

	t.Setenv("DB_USER", "envuser")
	t.Setenv("DB_PASSWORD", "envpass")
	c, src, err := loadCredentials(dir)
	if err != nil || c.User != "envuser" || !strings.Contains(src, "environment") {
		t.Fatalf("env fallback: %+v %s %v", c, src, err)
	}

	// Files win over env, and trailing newlines from the agent template are trimmed.
	os.WriteFile(filepath.Join(dir, "db-username"), []byte("todo\n"), 0o440)
	os.WriteFile(filepath.Join(dir, "db-password"), []byte("s3cret\n"), 0o440)
	c, src, err = loadCredentials(dir)
	if err != nil || c.User != "todo" || c.Password != "s3cret" || src != "secret-store files" {
		t.Fatalf("files: %+v %s %v", c, src, err)
	}

	// Rotation: rewriting the file is picked up on the next call.
	os.WriteFile(filepath.Join(dir, "db-password"), []byte("rotated"), 0o440)
	if c, _, _ = loadCredentials(dir); c.Password != "rotated" {
		t.Fatalf("rotation not picked up: %+v", c)
	}
}
