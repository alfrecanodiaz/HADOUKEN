package storage

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMigracionesSeAplicanUnaVez(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	migrations, err := loadMigrations(store.Dialect())
	if err != nil {
		t.Fatal(err)
	}
	if want := migrations[len(migrations)-1].version; version != want {
		t.Fatalf("SchemaVersion() = %d, want %d", version, want)
	}
	// Correr de nuevo no debe fallar ni duplicar nada.
	if err := store.migrate(ctx); err != nil {
		t.Fatalf("segunda migración: %v", err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != len(migrations) {
		t.Fatalf("schema_migrations tiene %d filas, want %d", count, len(migrations))
	}
	// Todas las tablas del esquema de docs/PLAN.md existen.
	for _, table := range []string{"users", "identities", "sessions", "favorites", "alerts", "alert_events",
		"assets", "price_history", "fx_rates", "exchange_quotes", "indicators", "portfolio_tx", "events"} {
		if _, err := store.db.ExecContext(ctx, `SELECT 1 FROM `+table+` LIMIT 1`); err != nil {
			t.Errorf("falta la tabla %s: %v", table, err)
		}
	}
}

func TestSesionesEnBase(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	now := time.Now()
	if err := store.CreateSession(ctx, "hash-vigente", "ana@correo.com.py", strings.Repeat("x", 400), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, "hash-vencida", "ana@correo.com.py", "", now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	user, err := store.SessionUser(ctx, "hash-vigente", now)
	if err != nil || user != "ana@correo.com.py" {
		t.Fatalf("SessionUser(vigente) = %q, %v", user, err)
	}
	if _, err := store.SessionUser(ctx, "hash-vencida", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SessionUser(vencida) error = %v", err)
	}
	removed, err := store.CleanupSessions(ctx, now)
	if err != nil || removed != 1 {
		t.Fatalf("CleanupSessions() = %d, %v", removed, err)
	}
	if err := store.DeleteSession(ctx, "hash-vigente"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SessionUser(ctx, "hash-vigente", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SessionUser(cerrada) error = %v", err)
	}
}

func TestIndicadores(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	for _, value := range []float64{40, 44} {
		if err := store.SaveIndicator(ctx, Indicator{Name: "fear_greed", Date: "2026-12-19", Value: value,
			Label: "Fear", Source: "alternative.me", UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.LatestIndicator(ctx, "fear_greed")
	if err != nil || got.Value != 44 || got.Date != "2026-12-19" {
		t.Fatalf("LatestIndicator() = %+v, %v", got, err)
	}
}

func TestHorasConMicrosegundosCoincidenEnClearStaleRanks(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	// Una hora con nanosegundos: Postgres guarda microsegundos, así que la
	// comparación por igualdad tiene que recortar igual en los dos lados.
	recorded := time.Date(2026, 12, 19, 10, 0, 0, 123456789, time.UTC)
	if err := store.SaveAssets(ctx, []Asset{{ID: "bitcoin", Symbol: "btc", Name: "Bitcoin", Rank: 1, Price: 1}}, recorded); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearStaleRanks(ctx, recorded); err != nil {
		t.Fatal(err)
	}
	assets, _, err := store.Assets(ctx, AssetQuery{Page: 1, PageSize: 10})
	if err != nil || len(assets) != 1 || assets[0].Rank != 1 {
		t.Fatalf("Assets() = %+v, %v", assets, err)
	}
	if got := assets[0].RecordedAt; !got.Equal(recorded.Truncate(time.Microsecond)) {
		t.Fatalf("RecordedAt = %v", got)
	}
}

func TestBusquedaSinDistinguirMayusculas(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	if err := store.SaveAssets(ctx, []Asset{{ID: "bitcoin", Symbol: "btc", Name: "Bitcoin", Rank: 1, Price: 1}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	assets, total, err := store.Assets(ctx, AssetQuery{Search: "BITCO", Page: 1, PageSize: 10})
	if err != nil || total != 1 || len(assets) != 1 {
		t.Fatalf("Assets(BITCO) = %d, %v", total, err)
	}
}

func TestWorkerLockUnaSolaInstancia(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("solo aplica a Postgres (TEST_DATABASE_URL)")
	}
	ctx := context.Background()
	first := openTestStore(t)
	second := openTestStore(t)
	name := "hadouken:test-lock:" + t.Name()

	lock, ok, err := first.TryWorkerLock(ctx, name)
	if err != nil || !ok {
		t.Fatalf("primer TryWorkerLock() = %v, %v", ok, err)
	}
	if err := lock.Check(ctx); err != nil {
		t.Fatalf("Check() = %v", err)
	}
	if _, ok, err := second.TryWorkerLock(ctx, name); err != nil || ok {
		t.Fatalf("segunda instancia tomó el lock: %v, %v", ok, err)
	}
	lock.Release()
	other, ok, err := second.TryWorkerLock(ctx, name)
	if err != nil || !ok {
		t.Fatalf("tras soltarlo, TryWorkerLock() = %v, %v", ok, err)
	}
	other.Release()
}
