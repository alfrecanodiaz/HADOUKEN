package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestMigraFXRatesSinProveedor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
CREATE TABLE fx_rates (base TEXT NOT NULL, currency TEXT NOT NULL, rate REAL NOT NULL,
  rate_date TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY (base, currency, rate_date));
INSERT INTO fx_rates VALUES ('USD', 'EUR', 0.92, '2026-12-01', '2026-12-01T10:00:00Z');`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() con base vieja: %v", err)
	}
	defer store.Close()
	rates, err := store.FX(context.Background(), ProviderECB)
	if err != nil || len(rates) != 1 || rates[0].Currency != "EUR" || rates[0].Provider != ProviderECB {
		t.Fatalf("FX(ECB) = %+v, %v", rates, err)
	}
}

func TestFXQuotesConDiaAnteriorEHistorial(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	now := time.Now().UTC()
	rates := []FXRate{
		{Provider: ProviderBCP, Base: "USD", Currency: "PYG", Rate: 6300, RateDate: "2026-12-03", UpdatedAt: now},
		{Provider: ProviderBCP, Base: "USD", Currency: "PYG", Rate: 6312.61, RateDate: "2026-12-04", UpdatedAt: now},
		{Provider: ProviderBCP, Base: "BRL", Currency: "PYG", Rate: 1183, RateDate: "2026-12-04", UpdatedAt: now},
		{Provider: ProviderECB, Base: "USD", Currency: "EUR", Rate: 0.92, RateDate: "2026-12-04", UpdatedAt: now},
	}
	if err := store.SaveFX(ctx, rates); err != nil {
		t.Fatalf("SaveFX() error = %v", err)
	}
	quotes, err := store.FXQuotes(ctx, ProviderBCP)
	if err != nil {
		t.Fatalf("FXQuotes() error = %v", err)
	}
	if len(quotes) != 2 {
		t.Fatalf("len = %d, want 2 (solo BCP, último día)", len(quotes))
	}
	usd := quotes[1]
	if usd.Base != "USD" || usd.Rate != 6312.61 || usd.PrevRate != 6300 || usd.PrevDate != "2026-12-03" {
		t.Fatalf("USD = %+v", usd)
	}
	if quotes[0].PrevRate != 0 {
		t.Fatalf("BRL no tiene día anterior: %+v", quotes[0])
	}
	points, err := store.FXHistory(ctx, ProviderBCP, "usd", "2026-12-01")
	if err != nil || len(points) != 2 || points[0].Date != "2026-12-03" {
		t.Fatalf("FXHistory() = %+v, %v", points, err)
	}
	if days, _ := store.FXDays(ctx, ProviderBCP, "USD"); days != 2 {
		t.Fatalf("FXDays = %d, want 2", days)
	}
}

func TestSaveExchangeQuotesSoloAgregaCuandoCambia(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	t0 := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	quote := ExchangeQuote{Source: "dolarpy", House: "chaco", HouseName: "Cambios Chaco", Currency: "USD",
		Buy: 6270, Sell: 6350, QuotedAt: t0}
	if err := store.SaveExchangeQuotes(ctx, []ExchangeQuote{quote}, t0); err != nil {
		t.Fatal(err)
	}
	quote.QuotedAt = t0.Add(10 * time.Minute)
	if err := store.SaveExchangeQuotes(ctx, []ExchangeQuote{quote}, t0.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var count int
	store.db.QueryRow(`SELECT COUNT(*) FROM exchange_quotes`).Scan(&count)
	if count != 1 {
		t.Fatalf("filas = %d, want 1 (mismo precio)", count)
	}
	quote.Sell = 6355
	quote.QuotedAt = t0.Add(20 * time.Minute)
	if err := store.SaveExchangeQuotes(ctx, []ExchangeQuote{quote}, t0.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	store.db.QueryRow(`SELECT COUNT(*) FROM exchange_quotes`).Scan(&count)
	if count != 2 {
		t.Fatalf("filas = %d, want 2 (cambió la venta)", count)
	}
	latest, err := store.LatestExchangeQuotes(ctx, "usd")
	if err != nil || len(latest) != 1 || latest[0].Sell != 6355 || !latest[0].QuotedAt.Equal(t0.Add(20*time.Minute)) {
		t.Fatalf("LatestExchangeQuotes() = %+v, %v", latest, err)
	}
}

func TestLatestExchangeQuotesDescartaSucursalesQueYaNoSePublican(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	old := ExchangeQuote{Source: "volpe", House: "chaco", HouseName: "Cambios Chaco", Branch: "Cerrada",
		Currency: "USD", Buy: 6200, Sell: 6300}
	if err := store.SaveExchangeQuotes(ctx, []ExchangeQuote{old}, t0); err != nil {
		t.Fatal(err)
	}
	current := old
	current.Branch = "Casa Central"
	if err := store.SaveExchangeQuotes(ctx, []ExchangeQuote{current}, t0.Add(5*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Otra fuente que dejó de responder hace horas sigue mostrando su última lectura.
	other := ExchangeQuote{Source: "dolarpy", House: "maxi", HouseName: "Maxicambios", Currency: "USD", Buy: 6280, Sell: 6345}
	if err := store.SaveExchangeQuotes(ctx, []ExchangeQuote{other}, t0); err != nil {
		t.Fatal(err)
	}
	latest, err := store.LatestExchangeQuotes(ctx, "USD")
	if err != nil {
		t.Fatal(err)
	}
	if len(latest) != 2 {
		t.Fatalf("len = %d, want 2: %+v", len(latest), latest)
	}
	for _, quote := range latest {
		if quote.Branch == "Cerrada" {
			t.Fatal("la sucursal que ya no se publica no debía aparecer")
		}
	}
	if err := store.CleanupExchangeQuotes(ctx, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	latest, _ = store.LatestExchangeQuotes(ctx, "USD")
	if len(latest) != 1 {
		t.Fatalf("tras limpiar quedan %d, want 1", len(latest))
	}
}
