package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agente-hadoken/backend/internal/config"
	"agente-hadoken/backend/internal/storage"
)

// Las respuestas siguen la forma documentada (CoinGecko /coins/{id}/market_chart
// y Binance /api/v3/klines); el contenedor de pruebas no llega a esas APIs.

func chartBody(start time.Time, step time.Duration, n int, price float64) string {
	var b strings.Builder
	b.WriteString(`{"prices":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "[%d,%g]", start.Add(time.Duration(i)*step).UnixMilli(), price)
	}
	b.WriteString(`],"market_caps":[],"total_volumes":[]}`)
	return b.String()
}

func klinesBody(end time.Time, step time.Duration, n int, price float64) string {
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i < n; i++ {
		open := end.Add(-time.Duration(n-i) * step)
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `[%d,"1","2","0.5","%g","10",%d,"0",1,"0","0","0"]`,
			open.UnixMilli(), price, open.Add(step).UnixMilli()-1)
	}
	b.WriteByte(']')
	return b.String()
}

func TestParseCoinGeckoChart(t *testing.T) {
	points, err := ParseCoinGeckoChart([]byte(`{"prices":[[1734566400000,101234.5],[1734652800000,0],[1734739200000,99000.25]]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 || points[0].Price != 101234.5 || !points[0].At.Equal(time.Date(2024, 12, 19, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("points = %+v", points)
	}
	if _, err := ParseCoinGeckoChart([]byte(`{"prices":[]}`)); err == nil {
		t.Fatal("sin precios debía fallar")
	}
}

func TestParseBinanceKlinesDescartaLaVelaAbierta(t *testing.T) {
	end := time.Now().UTC().Truncate(time.Hour)
	body := klinesBody(end.Add(time.Hour), time.Hour, 3, 42.5) // la última cierra en el futuro
	points, err := ParseBinanceKlines([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 || !points[1].At.Equal(end) || points[1].Price != 42.5 {
		t.Fatalf("points = %+v", points)
	}
}

func TestStatusErrorRateLimited(t *testing.T) {
	err := fmt.Errorf("envuelto: %w", &statusError{source: "CoinGecko", code: 429})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatal("HTTP 429 debía ser ErrRateLimited")
	}
	if errors.Is(&statusError{source: "CoinGecko", code: 404}, ErrRateLimited) {
		t.Fatal("HTTP 404 no es límite de llamadas")
	}
}

func TestMergeTiers(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	daily := []storage.PricePoint{{At: now.AddDate(0, 0, -200), Price: 1}, {At: now.AddDate(0, 0, -30), Price: 2}}
	hourly := []storage.PricePoint{{At: now.AddDate(0, 0, -95), Price: 3}, {At: now.AddDate(0, 0, -10), Price: 4}, {At: now.Add(-time.Hour), Price: 5}}
	got := mergeTiers(daily, hourly, now)
	if len(got) != 2 || got[0].Price != 1 || got[1].Price != 4 {
		t.Fatalf("mergeTiers = %+v", got)
	}
}

func newHistorySyncer(t *testing.T, cg, binance *httptest.Server) (*Syncer, *storage.Store) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "market.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	err = store.SaveAssets(context.Background(), []storage.Asset{
		{ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Rank: 1, Price: 100, SparklineIn7d: []float64{}},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{HistoryBackfillTop: 10, HistoryBackfillInterval: 2 * time.Millisecond}
	return &Syncer{
		store:  store,
		cfg:    cfg,
		chart:  NewCoinGeckoChartClient(cg.URL, "clave-de-prueba", ""),
		klines: NewBinanceKlinesClient(binance.URL),
		status: Status{ExchangeSources: map[string]SourceStatus{}},
	}, store
}

func TestBackfillDesdeCoinGecko(t *testing.T) {
	now := time.Now().UTC()
	var cgCalls, binanceCalls atomic.Int32
	cg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cgCalls.Add(1)
		if r.URL.Path != "/coins/bitcoin/market_chart" || r.Header.Get("x-cg-pro-api-key") == "" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("days") == "365" {
			fmt.Fprint(w, chartBody(now.AddDate(0, 0, -365).Truncate(24*time.Hour), 24*time.Hour, 366, 90))
			return
		}
		fmt.Fprint(w, chartBody(now.AddDate(0, 0, -90), time.Hour, 90*24, 95))
	}))
	defer cg.Close()
	binance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		binanceCalls.Add(1)
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	defer binance.Close()
	syncer, store := newHistorySyncer(t, cg, binance)
	syncer.backfillOne(context.Background())

	if cgCalls.Load() != 2 || binanceCalls.Load() != 0 {
		t.Fatalf("llamadas CoinGecko %d, Binance %d", cgCalls.Load(), binanceCalls.Load())
	}
	status, source, _ := store.BackfillStatus(context.Background(), "bitcoin")
	if status != storage.BackfillDone || source != HistorySourceCoinGecko {
		t.Fatalf("estado = %q %q", status, source)
	}
	year, _ := store.History(context.Background(), "bitcoin", now.AddDate(-1, 0, -1))
	// ~275 diarios (365 a 90 días) + ~2136 horarios (90 días a 24 h) + 1 propio.
	if len(year) < 2300 || len(year) > 2500 {
		t.Fatalf("puntos del año = %d", len(year))
	}
	if syncer.Status().History.LastSource != HistorySourceCoinGecko {
		t.Fatalf("status = %+v", syncer.Status().History)
	}
}

func TestBackfillCaeABinanceConLimite(t *testing.T) {
	now := time.Now().UTC()
	cg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "too many", http.StatusTooManyRequests)
	}))
	defer cg.Close()
	var hourlyCalls atomic.Int32
	binance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("symbol") != "BTCUSDT" {
			http.Error(w, "símbolo", http.StatusBadRequest)
			return
		}
		if q.Get("interval") == "1d" {
			fmt.Fprint(w, klinesBody(now.Truncate(24*time.Hour), 24*time.Hour, 365, 101))
			return
		}
		hourlyCalls.Add(1)
		end := now.Truncate(time.Hour)
		if v := q.Get("endTime"); v != "" {
			var ms int64
			fmt.Sscan(v, &ms)
			end = time.UnixMilli(ms + 1).Truncate(time.Hour)
		}
		fmt.Fprint(w, klinesBody(end, time.Hour, 1000, 99))
	}))
	defer binance.Close()
	syncer, store := newHistorySyncer(t, cg, binance)
	syncer.backfillOne(context.Background())

	if syncer.coinGeckoAvailable() {
		t.Fatal("CoinGecko debía quedar en pausa tras el 429")
	}
	if hourlyCalls.Load() != 3 {
		t.Fatalf("llamadas horarias a Binance = %d, want 3", hourlyCalls.Load())
	}
	status, source, _ := store.BackfillStatus(context.Background(), "bitcoin")
	if status != storage.BackfillDone || source != HistorySourceBinance {
		t.Fatalf("estado = %q %q", status, source)
	}
}

func TestBackfillRechazaOtroParConElMismoTicker(t *testing.T) {
	now := time.Now().UTC()
	cg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer cg.Close()
	binance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, klinesBody(now.Truncate(24*time.Hour), 24*time.Hour, 365, 3)) // precio de otra moneda
	}))
	defer binance.Close()
	syncer, store := newHistorySyncer(t, cg, binance)
	syncer.backfillOne(context.Background())
	status, _, _ := store.BackfillStatus(context.Background(), "bitcoin")
	if status != storage.BackfillRequested { // fallido con reintentos pendientes
		t.Fatalf("estado = %q", status)
	}
	if !strings.Contains(syncer.Status().History.LastError, "no coincide") {
		t.Fatalf("error = %q", syncer.Status().History.LastError)
	}
}

func TestParsersConRespuestasReales(t *testing.T) {
	body, err := os.ReadFile("testdata/live_coingecko_market_chart_365_2026-12-20.json")
	if err != nil {
		t.Fatal(err)
	}
	points, err := ParseCoinGeckoChart(body)
	if err != nil || len(points) != 366 {
		t.Fatalf("CoinGecko: %d puntos, %v", len(points), err)
	}
	// Con interval=daily los puntos caen a las 00:00 UTC, salvo el último (el precio actual).
	if points[0].At.Hour() != 0 || points[0].At.Minute() != 0 {
		t.Fatalf("primer punto a las %v", points[0].At)
	}
	body, err = os.ReadFile("testdata/live_binance_klines_1d_2026-12-20.json")
	if err != nil {
		t.Fatal(err)
	}
	klines, err := ParseBinanceKlines(body)
	if err != nil || len(klines) < 2 || klines[0].At.Hour() != 0 || klines[0].Price != 45741.63 {
		t.Fatalf("Binance: %+v, %v", klines, err)
	}
}
