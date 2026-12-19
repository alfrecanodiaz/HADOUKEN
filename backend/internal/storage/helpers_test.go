package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// openTestStore abre una base vacía para una prueba. Por defecto es SQLite en
// un archivo temporal. Con TEST_DATABASE_URL=postgres://… las mismas pruebas
// corren contra Postgres, cada una en su propio esquema que se borra al final:
//
//	TEST_DATABASE_URL=postgres://postgres@127.0.0.1:5432/hadouken_test?sslmode=disable go test ./...
func openTestStore(t *testing.T) *Store {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		store, err := Open(filepath.Join(t.TempDir(), "market.db"))
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() { store.Close() })
		return store
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	schema := "test_" + hex.EncodeToString(suffix)
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		admin.Close()
		t.Fatalf("crear esquema de prueba: %v", err)
	}
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	store, err := Open(parsed.String())
	if err != nil {
		t.Fatalf("Open(postgres) error = %v", err)
	}
	t.Cleanup(func() {
		store.Close()
		_, _ = admin.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		admin.Close()
	})
	return store
}
