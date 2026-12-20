package portfolio

import (
	"errors"
	"math"
	"testing"
	"time"

	"agente-hadoken/backend/internal/storage"
)

func day(d int) time.Time { return time.Date(2026, 12, d, 15, 0, 0, 0, time.UTC) }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6*math.Max(1, math.Abs(b)) }

func tx(id int64, asset, side string, qty, price float64, at time.Time) storage.PortfolioTx {
	return storage.PortfolioTx{ID: id, AssetID: asset, Side: side, Quantity: qty, Price: price, ExecutedAt: at}
}

func testRates() Rates {
	return NewRates([]storage.FXPoint{
		{Date: "2026-12-01", Rate: 7000},
		{Date: "2026-12-04", Rate: 7100},
		{Date: "2026-12-10", Rate: 7200},
	}, time.UTC)
}

func TestRatesAt(t *testing.T) {
	r := testRates()
	cases := []struct {
		at   time.Time
		want float64
	}{
		{time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), 7000}, // antes del histórico: la primera
		{day(1), 7000},
		{day(3), 7000}, // sin publicación: rige la anterior
		{day(4), 7100},
		{day(19), 7200},
	}
	for _, c := range cases {
		if got := r.At(c.at); got != c.want {
			t.Errorf("At(%s) = %v, quería %v", c.at.Format("2006-01-02"), got, c.want)
		}
	}
	if !r.Approximate(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)) || r.Approximate(day(2)) {
		t.Error("Approximate() no marca bien las fechas anteriores al histórico")
	}
	if NewRates(nil, nil).At(day(1)) != 0 {
		t.Error("sin tasas At() debe dar 0")
	}
}

func TestSummarizeAverageCost(t *testing.T) {
	txs := []storage.PortfolioTx{
		tx(1, "bitcoin", storage.SideBuy, 1, 100, day(1)),  // ₲ 700.000
		tx(2, "bitcoin", storage.SideBuy, 1, 200, day(4)),  // ₲ 1.420.000
		tx(3, "bitcoin", storage.SideSell, 1, 300, day(5)), // costo prom. 150
		tx(4, "ethereum", storage.SideBuy, 10, 10, day(2)),
	}
	assets := map[string]storage.Asset{
		"bitcoin":  {ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Price: 400, Change24h: 25},
		"ethereum": {ID: "ethereum", Symbol: "ETH", Name: "Ethereum", Price: 5, Change24h: 0},
	}
	s := Summarize(txs, assets, testRates(), 7300)
	if !s.HasPYG || s.PYGApprox {
		t.Fatalf("HasPYG=%v PYGApprox=%v", s.HasPYG, s.PYGApprox)
	}
	if len(s.Holdings) != 2 || s.Holdings[0].AssetID != "bitcoin" {
		t.Fatalf("tenencias = %+v", s.Holdings)
	}
	btc := s.Holdings[0]
	if !near(btc.Quantity, 1) || !near(btc.AvgCostUSD, 150) || !near(btc.CostUSD, 150) || !near(btc.ValueUSD, 400) {
		t.Fatalf("bitcoin = %+v", btc)
	}
	if !near(btc.PnLUSD, 250) || !near(btc.PnLPct, 250.0/150*100) || !near(btc.RealizedUSD, 150) {
		t.Fatalf("resultado bitcoin = %+v", btc)
	}
	// Costo en ₲: la mitad de (700.000 + 1.420.000) tras vender una de dos unidades.
	if !near(btc.CostPYG, 1060000) || !near(btc.ValuePYG, 400*7300) || !near(btc.PnLPYG, 400*7300-1060000) {
		t.Fatalf("guaraníes bitcoin = %+v", btc)
	}
	// Valor de hace 24 h: 400 / 1,25 = 320 → cambio del día 80.
	if !near(btc.DayChangeUSD, 80) {
		t.Fatalf("cambio del día = %v", btc.DayChangeUSD)
	}
	tot := s.Totals
	if !near(tot.ValueUSD, 450) || !near(tot.CostUSD, 250) || !near(tot.PnLUSD, 200) || !near(tot.RealizedUSD, 150) {
		t.Fatalf("totales = %+v", tot)
	}
	// Realizado en ₲: 300 × 7100 (día 5) − 1.060.000.
	if !near(tot.RealizedPYG, 300*7100-1060000) {
		t.Fatalf("realizado ₲ = %v", tot.RealizedPYG)
	}
	if !near(s.Holdings[0].Share+s.Holdings[1].Share, 100) || !near(tot.DayChangePct, 80.0/370*100) {
		t.Fatalf("participación o día: %+v", s)
	}
}

func TestSummarizeClosedPositionAndMissingFX(t *testing.T) {
	txs := []storage.PortfolioTx{
		tx(1, "solana", storage.SideBuy, 2, 50, day(1)),
		tx(2, "solana", storage.SideSell, 2, 40, day(2)),
	}
	s := Summarize(txs, map[string]storage.Asset{}, NewRates(nil, nil), 0)
	if len(s.Holdings) != 0 || s.HasPYG {
		t.Fatalf("summary = %+v", s)
	}
	if !near(s.Totals.RealizedUSD, -20) || s.Totals.ValueUSD != 0 || s.Totals.RealizedPYG != 0 {
		t.Fatalf("totales = %+v", s.Totals)
	}
}

func TestSummarizeWithoutPriceUsesLastTrade(t *testing.T) {
	txs := []storage.PortfolioTx{tx(1, "vieja", storage.SideBuy, 3, 2, day(1))}
	s := Summarize(txs, map[string]storage.Asset{}, testRates(), 7300)
	h := s.Holdings[0]
	if h.HasPrice || h.Price != 2 || h.ValueUSD != 6 || h.Name != "vieja" {
		t.Fatalf("tenencia = %+v", h)
	}
}

func TestValidateOversell(t *testing.T) {
	txs := []storage.PortfolioTx{
		tx(1, "bitcoin", storage.SideBuy, 0.3, 100, day(2)),
		tx(2, "bitcoin", storage.SideSell, 0.1, 100, day(3)),
		tx(3, "bitcoin", storage.SideSell, 0.2, 100, day(4)),
	}
	if err := Validate(txs); err != nil {
		t.Fatalf("vender todo (0,3 − 0,1 − 0,2) debe valer: %v", err)
	}
	// Venta antes de la compra.
	early := append(txs, tx(4, "bitcoin", storage.SideSell, 0.1, 100, day(1)))
	var oversell *OversellError
	if err := Validate(early); !errors.Is(err, ErrOversell) || !errors.As(err, &oversell) || oversell.AssetID != "bitcoin" {
		t.Fatalf("Validate() = %v, quería ErrOversell", err)
	}
	// Sin la compra, las ventas quedan sin respaldo.
	if err := Validate(txs[1:]); !errors.Is(err, ErrOversell) {
		t.Fatalf("Validate() sin compra = %v", err)
	}
}

func TestSeriesUsesHistoryAndCurrentPrice(t *testing.T) {
	txs := []storage.PortfolioTx{
		tx(1, "bitcoin", storage.SideBuy, 2, 100, day(2)),
		tx(2, "bitcoin", storage.SideSell, 1, 150, day(4)),
	}
	histories := map[string][]storage.PricePoint{
		"bitcoin": {
			{At: day(1), Price: 90},
			{At: day(3), Price: 120},
			{At: day(5), Price: 160},
		},
	}
	from, to := day(1), day(6)
	points := Series(txs, histories, map[string]float64{"bitcoin": 170}, testRates(), from, to, 24*time.Hour)
	if len(points) != 6 {
		t.Fatalf("puntos = %d, quería 6", len(points))
	}
	want := []struct{ value, cost float64 }{
		{0, 0},     // día 1: todavía sin compras
		{180, 200}, // día 2: 2 × 90 (última cotización), costo 200
		{240, 200}, // día 3: 2 × 120
		{120, 100}, // día 4: queda 1 × 120
		{160, 100}, // día 5: 1 × 160
		{170, 100}, // final: precio actual
	}
	for i, w := range want {
		if !near(points[i].ValueUSD, w.value) || !near(points[i].CostUSD, w.cost) {
			t.Errorf("punto %d = %+v, quería valor %v costo %v", i, points[i], w.value, w.cost)
		}
	}
	if !near(points[5].ValuePYG, 170*7100) || !near(points[5].CostPYG, 700000) {
		t.Errorf("valor en ₲ final = %v", points[5].ValuePYG)
	}
}

func TestSeriesFallsBackToTradePrice(t *testing.T) {
	txs := []storage.PortfolioTx{tx(1, "nueva", storage.SideBuy, 4, 2.5, day(2))}
	points := Series(txs, nil, nil, Rates{}, day(2), day(3), 12*time.Hour)
	if len(points) != 3 || !near(points[0].ValueUSD, 10) || points[0].ValuePYG != 0 {
		t.Fatalf("puntos = %+v", points)
	}
}

func TestStepAndStart(t *testing.T) {
	cases := map[time.Duration]time.Duration{
		7 * 24 * time.Hour:       time.Hour,
		30 * 24 * time.Hour:      4 * time.Hour,
		90 * 24 * time.Hour:      12 * time.Hour,
		365 * 24 * time.Hour:     24 * time.Hour,
		3 * 365 * 24 * time.Hour: 72 * time.Hour,
	}
	for span, want := range cases {
		if got := Step(span); got != want {
			t.Errorf("Step(%v) = %v, quería %v", span, got, want)
		}
	}
	txs := []storage.PortfolioTx{tx(1, "a", storage.SideBuy, 1, 1, day(10))}
	if !Start(txs, day(1)).Equal(day(10)) || !Start(txs, day(12)).Equal(day(12)) || !Start(nil, day(1)).IsZero() {
		t.Error("Start() no elige el inicio correcto")
	}
}

func TestSummarizeGuaraniPrices(t *testing.T) {
	// Compra de 500 USDT a ₲ 7.150 el día 5 (dólar BCP 7.100) y venta de 100 a ₲ 7.300 el día 12 (7.200).
	buy := tx(1, "tether", storage.SideBuy, 500, 7150, day(5))
	buy.Currency = storage.CurrencyPYG
	sell := tx(2, "tether", storage.SideSell, 100, 7300, day(12))
	sell.Currency = storage.CurrencyPYG
	assets := map[string]storage.Asset{"tether": {ID: "tether", Symbol: "USDT", Name: "Tether", Price: 1}}
	s := Summarize([]storage.PortfolioTx{buy, sell}, assets, testRates(), 7300)
	h := s.Holdings[0]
	if !near(h.Quantity, 400) || !near(h.CostPYG, 400*7150) || !near(h.CostUSD, 400*7150/7100.0) {
		t.Fatalf("tenencia = %+v", h)
	}
	// Valor de hoy: 400 USDT × $1 × ₲ 7.300.
	if !near(h.ValuePYG, 400*7300) || !near(h.PnLPYG, 400*(7300-7150)) {
		t.Fatalf("guaraníes = %+v", h)
	}
	if !near(s.Totals.RealizedPYG, 100*(7300-7150)) || !near(s.Totals.RealizedUSD, 100*(7300/7200.0-7150/7100.0)) {
		t.Fatalf("realizado = %+v", s.Totals)
	}
	if usd, pyg := Prices(buy, 0); usd != 0 || pyg != 7150 {
		t.Fatalf("Prices() sin tasa = %v, %v", usd, pyg)
	}
}
