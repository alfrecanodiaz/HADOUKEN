// Package portfolio calcula la cartera de un usuario a partir de sus
// operaciones (tabla portfolio_tx): tenencias, costo promedio, resultado en
// dólares y en guaraníes, y la evolución del valor en el tiempo.
//
// Método de costo: promedio ponderado. Cada compra suma cantidad y costo; cada
// venta saca cantidad al costo promedio del momento y deja el resultado
// realizado (precio de venta − costo promedio). Cada operación se carga en
// dólares o en guaraníes y se convierte a la otra moneda con el dólar del BCP
// del día en que se hizo, así el resultado en ₲ incluye también la variación
// del dólar.
package portfolio

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"agente-hadoken/backend/internal/storage"
)

// ErrOversell indica que una venta deja la tenencia por debajo de cero en
// algún momento del historial de operaciones.
var ErrOversell = errors.New("venta mayor que la tenencia")

// OversellError dice qué activo y en qué fecha quedaría en negativo.
type OversellError struct {
	AssetID string
	At      time.Time
}

func (e *OversellError) Error() string {
	return fmt.Sprintf("la venta de %s del %s supera la tenencia", e.AssetID, e.At.Format("2006-01-02"))
}

func (e *OversellError) Is(target error) bool { return target == ErrOversell }

// epsilon tolera el redondeo de punto flotante al vender todo.
const epsilon = 1e-9

// sorted devuelve una copia de las operaciones en orden cronológico.
func sorted(txs []storage.PortfolioTx) []storage.PortfolioTx {
	out := append([]storage.PortfolioTx(nil), txs...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ExecutedAt.Equal(out[j].ExecutedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].ExecutedAt.Before(out[j].ExecutedAt)
	})
	return out
}

// Validate recorre las operaciones en orden y falla si alguna venta supera la
// tenencia de ese momento. Se usa al agregar una venta y al borrar una compra.
func Validate(txs []storage.PortfolioTx) error {
	qty := map[string]float64{}
	for _, tx := range sorted(txs) {
		if tx.Side == storage.SideSell {
			held := qty[tx.AssetID]
			if tx.Quantity > held+epsilon*math.Max(1, held) {
				return &OversellError{AssetID: tx.AssetID, At: tx.ExecutedAt}
			}
			qty[tx.AssetID] = math.Max(0, held-tx.Quantity)
			continue
		}
		qty[tx.AssetID] += tx.Quantity
	}
	return nil
}

// Rates devuelve los guaraníes por dólar del BCP vigentes en un momento.
type Rates struct {
	dates []string
	rates []float64
	loc   *time.Location
}

// NewRates arma la tabla a partir de la serie diaria del BCP (ordenada por fecha).
func NewRates(points []storage.FXPoint, loc *time.Location) Rates {
	r := Rates{loc: loc}
	for _, p := range points {
		if p.Rate > 0 {
			r.dates = append(r.dates, p.Date)
			r.rates = append(r.rates, p.Rate)
		}
	}
	if r.loc == nil {
		r.loc = time.UTC
	}
	return r
}

// Empty indica que no hay ninguna tasa cargada.
func (r Rates) Empty() bool { return len(r.rates) == 0 }

// Approximate indica si una fecha es anterior a la primera tasa guardada: en
// ese caso At devuelve la primera, que es una aproximación.
func (r Rates) Approximate(t time.Time) bool {
	return len(r.dates) > 0 && t.In(r.loc).Format("2006-01-02") < r.dates[0]
}

// At devuelve la última tasa publicada hasta ese día (los fines de semana y
// feriados rige la del día hábil anterior). Antes de la primera tasa guardada
// usa la primera; sin datos devuelve 0.
func (r Rates) At(t time.Time) float64 {
	if len(r.rates) == 0 {
		return 0
	}
	day := t.In(r.loc).Format("2006-01-02")
	i := sort.Search(len(r.dates), func(i int) bool { return r.dates[i] > day })
	if i == 0 {
		return r.rates[0]
	}
	return r.rates[i-1]
}

// position es el estado de un activo mientras se recorren las operaciones.
type position struct {
	qty, costUSD, costPYG    float64
	realizedUSD, realizedPYG float64
	lastPrice                float64
}

// Prices devuelve el precio por unidad de una operación en dólares y en
// guaraníes. Una operación en ₲ se pasa a dólares con el dólar del BCP de su
// fecha (rate); una en dólares, a guaraníes con esa misma tasa. Sin tasa, el
// lado convertido queda en 0.
func Prices(tx storage.PortfolioTx, rate float64) (usd, pyg float64) {
	if tx.Currency == storage.CurrencyPYG {
		if rate > 0 {
			return tx.Price / rate, tx.Price
		}
		return 0, tx.Price
	}
	return tx.Price, tx.Price * rate
}

func (p *position) apply(tx storage.PortfolioTx, rate float64) {
	priceUSD, pricePYG := Prices(tx, rate)
	p.lastPrice = priceUSD
	if tx.Side == storage.SideSell {
		if p.qty <= 0 {
			return
		}
		qty := math.Min(tx.Quantity, p.qty)
		share := qty / p.qty
		outUSD, outPYG := p.costUSD*share, p.costPYG*share
		p.realizedUSD += qty*priceUSD - outUSD
		p.realizedPYG += qty*pricePYG - outPYG
		p.costUSD -= outUSD
		p.costPYG -= outPYG
		p.qty -= qty
		if p.qty <= epsilon*math.Max(1, qty) {
			p.qty, p.costUSD, p.costPYG = 0, 0, 0
		}
		return
	}
	p.qty += tx.Quantity
	p.costUSD += tx.Quantity * priceUSD
	p.costPYG += tx.Quantity * pricePYG
}

// Holding es una tenencia abierta valuada al precio actual.
type Holding struct {
	AssetID   string  `json:"asset_id"`
	Symbol    string  `json:"symbol"`
	Name      string  `json:"name"`
	Image     string  `json:"image"`
	Price     float64 `json:"price"`
	Change24h float64 `json:"change_24h"`
	// HasPrice es false si el activo ya no tiene cotización: se valúa al precio
	// de la última operación.
	HasPrice     bool    `json:"has_price"`
	Quantity     float64 `json:"quantity"`
	ValueUSD     float64 `json:"value_usd"`
	ValuePYG     float64 `json:"value_pyg"`
	AvgCostUSD   float64 `json:"avg_cost_usd"`
	CostUSD      float64 `json:"cost_usd"`
	CostPYG      float64 `json:"cost_pyg"`
	PnLUSD       float64 `json:"pnl_usd"`
	PnLPct       float64 `json:"pnl_pct"`
	PnLPYG       float64 `json:"pnl_pyg"`
	PnLPYGPct    float64 `json:"pnl_pyg_pct"`
	RealizedUSD  float64 `json:"realized_usd"`
	DayChangeUSD float64 `json:"day_change_usd"`
	Share        float64 `json:"share"`
}

// Totals resume toda la cartera.
type Totals struct {
	ValueUSD     float64 `json:"value_usd"`
	ValuePYG     float64 `json:"value_pyg"`
	CostUSD      float64 `json:"cost_usd"`
	CostPYG      float64 `json:"cost_pyg"`
	PnLUSD       float64 `json:"pnl_usd"`
	PnLPct       float64 `json:"pnl_pct"`
	PnLPYG       float64 `json:"pnl_pyg"`
	PnLPYGPct    float64 `json:"pnl_pyg_pct"`
	RealizedUSD  float64 `json:"realized_usd"`
	RealizedPYG  float64 `json:"realized_pyg"`
	DayChangeUSD float64 `json:"day_change_usd"`
	DayChangePct float64 `json:"day_change_pct"`
}

// Summary es la cartera completa al momento del cálculo.
type Summary struct {
	Holdings []Holding `json:"holdings"`
	Totals   Totals    `json:"totals"`
	// HasPYG es false mientras no haya ninguna tasa del BCP cargada.
	HasPYG bool `json:"has_pyg"`
	// PYGApprox avisa que alguna operación es anterior al histórico del BCP
	// guardado y se convirtió con la primera tasa disponible.
	PYGApprox bool `json:"pyg_approx"`
}

func pct(part, base float64) float64 {
	if base <= 0 {
		return 0
	}
	return part / base * 100
}

// Summarize valúa las operaciones con los precios actuales (assets) y el dólar
// del BCP de hoy (usdPYG, 0 si no hay). rates da el dólar de cada fecha.
func Summarize(txs []storage.PortfolioTx, assets map[string]storage.Asset, rates Rates, usdPYG float64) Summary {
	positions := map[string]*position{}
	order := []string{}
	summary := Summary{Holdings: []Holding{}, HasPYG: usdPYG > 0 && !rates.Empty()}
	for _, tx := range sorted(txs) {
		p, ok := positions[tx.AssetID]
		if !ok {
			p = &position{}
			positions[tx.AssetID] = p
			order = append(order, tx.AssetID)
		}
		if rates.Approximate(tx.ExecutedAt) {
			summary.PYGApprox = true
		}
		p.apply(tx, rates.At(tx.ExecutedAt))
	}
	t := &summary.Totals
	for _, id := range order {
		p := positions[id]
		t.RealizedUSD += p.realizedUSD
		t.RealizedPYG += p.realizedPYG
		if p.qty <= 0 {
			continue
		}
		asset, known := assets[id]
		h := Holding{AssetID: id, Symbol: asset.Symbol, Name: asset.Name, Image: asset.Image,
			Quantity: p.qty, CostUSD: p.costUSD, CostPYG: p.costPYG, RealizedUSD: p.realizedUSD}
		if h.Name == "" {
			h.Name = id
		}
		h.HasPrice = known && asset.Price > 0
		h.Price = p.lastPrice
		if h.HasPrice {
			h.Price = asset.Price
			h.Change24h = asset.Change24h
		}
		h.ValueUSD = h.Quantity * h.Price
		h.AvgCostUSD = p.costUSD / p.qty
		h.PnLUSD = h.ValueUSD - h.CostUSD
		h.PnLPct = pct(h.PnLUSD, h.CostUSD)
		if h.HasPrice && h.Change24h > -100 {
			// Valor de hace 24 h = valor actual / (1 + variación).
			h.DayChangeUSD = h.ValueUSD - h.ValueUSD/(1+h.Change24h/100)
		}
		if summary.HasPYG {
			h.ValuePYG = h.ValueUSD * usdPYG
			h.PnLPYG = h.ValuePYG - h.CostPYG
			h.PnLPYGPct = pct(h.PnLPYG, h.CostPYG)
		}
		t.ValueUSD += h.ValueUSD
		t.CostUSD += h.CostUSD
		t.CostPYG += h.CostPYG
		t.DayChangeUSD += h.DayChangeUSD
		summary.Holdings = append(summary.Holdings, h)
	}
	for i := range summary.Holdings {
		summary.Holdings[i].Share = pct(summary.Holdings[i].ValueUSD, t.ValueUSD)
	}
	sort.SliceStable(summary.Holdings, func(i, j int) bool {
		return summary.Holdings[i].ValueUSD > summary.Holdings[j].ValueUSD
	})
	t.PnLUSD = t.ValueUSD - t.CostUSD
	t.PnLPct = pct(t.PnLUSD, t.CostUSD)
	t.DayChangePct = pct(t.DayChangeUSD, t.ValueUSD-t.DayChangeUSD)
	if summary.HasPYG {
		t.ValuePYG = t.ValueUSD * usdPYG
		t.PnLPYG = t.ValuePYG - t.CostPYG
		t.PnLPYGPct = pct(t.PnLPYG, t.CostPYG)
	} else {
		t.CostPYG, t.RealizedPYG = 0, 0
		for i := range summary.Holdings {
			summary.Holdings[i].CostPYG = 0
		}
	}
	return summary
}

// Point es el valor de la cartera en un momento.
type Point struct {
	At       time.Time `json:"at"`
	ValueUSD float64   `json:"value_usd"`
	CostUSD  float64   `json:"cost_usd"`
	ValuePYG float64   `json:"value_pyg,omitempty"`
	CostPYG  float64   `json:"cost_pyg,omitempty"`
}

// Step elige cada cuánto hay un punto según el período, para unos 170 puntos
// como máximo: por hora en 7 días, cada 4 h en 30, cada 12 h en 90 y uno por
// día en un año o más.
func Step(span time.Duration) time.Duration {
	switch {
	case span <= 8*24*time.Hour:
		return time.Hour
	case span <= 31*24*time.Hour:
		return 4 * time.Hour
	case span <= 92*24*time.Hour:
		return 12 * time.Hour
	}
	days := int(span / (24 * time.Hour) / 365)
	return time.Duration(max(1, days)) * 24 * time.Hour
}

// Start devuelve desde cuándo graficar: el inicio del período o la primera
// operación, lo que sea más tarde. Cero si no hay operaciones.
func Start(txs []storage.PortfolioTx, from time.Time) time.Time {
	if len(txs) == 0 {
		return time.Time{}
	}
	first := sorted(txs)[0].ExecutedAt
	if first.After(from) {
		return first
	}
	return from
}

// AssetIDs devuelve los activos que tuvieron tenencia en algún momento.
func AssetIDs(txs []storage.PortfolioTx) []string {
	seen := map[string]bool{}
	ids := []string{}
	for _, tx := range txs {
		if !seen[tx.AssetID] {
			seen[tx.AssetID] = true
			ids = append(ids, tx.AssetID)
		}
	}
	return ids
}

// Series arma la evolución del valor entre from y to, un punto cada step, más
// un punto final en to con los precios actuales (current). Cada activo se
// valúa con la última cotización del historial propio hasta ese momento; si
// todavía no hay ninguna, con el precio de su última operación.
func Series(txs []storage.PortfolioTx, histories map[string][]storage.PricePoint, current map[string]float64,
	rates Rates, from, to time.Time, step time.Duration) []Point {
	if len(txs) == 0 || !from.Before(to) || step <= 0 {
		return []Point{}
	}
	txs = sorted(txs)
	times := []time.Time{}
	for at := from; at.Before(to); at = at.Add(step) {
		times = append(times, at)
	}
	times = append(times, to)

	positions := map[string]*position{}
	cursor := map[string]int{}
	next := 0
	points := make([]Point, 0, len(times))
	for i, at := range times {
		for next < len(txs) && !txs[next].ExecutedAt.After(at) {
			tx := txs[next]
			p := positions[tx.AssetID]
			if p == nil {
				p = &position{}
				positions[tx.AssetID] = p
			}
			p.apply(tx, rates.At(tx.ExecutedAt))
			next++
		}
		point := Point{At: at}
		for id, p := range positions {
			if p.qty <= 0 {
				continue
			}
			price := p.lastPrice
			history := histories[id]
			c := cursor[id]
			for c < len(history) && !history[c].At.After(at) {
				c++
			}
			cursor[id] = c
			if c > 0 {
				price = history[c-1].Price
			}
			if i == len(times)-1 && current[id] > 0 {
				price = current[id]
			}
			point.ValueUSD += p.qty * price
			point.CostUSD += p.costUSD
			point.CostPYG += p.costPYG
		}
		if rate := rates.At(at); rate > 0 {
			point.ValuePYG = point.ValueUSD * rate
		} else {
			point.CostPYG = 0
		}
		points = append(points, point)
	}
	return points
}
