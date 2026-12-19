package market

import (
	"sort"
	"time"

	"agente-hadoken/backend/internal/storage"
)

// StaleAfter marca un dato de casa de cambio como viejo (docs/PLAN.md: 3 h).
const StaleAfter = 3 * time.Hour

var sourceNames = map[string]string{
	SourceDolarPy:  "DolarPy",
	SourceVolpe:    "Cotizaciones Volpe",
	SourceCriptoYa: "CriptoYa",
}

// referenceHouses son referencias oficiales que DolarPy publica junto a las casas.
var referenceHouses = map[string]bool{"bcp": true, "set": true}

// BoardRow es una casa de la pizarra: el dato de una sucursal real (la de
// menor venta cuando la fuente publica varias) con su hora y su fuente.
type BoardRow struct {
	House      string    `json:"house"`
	Name       string    `json:"name"`
	Branch     string    `json:"branch,omitempty"`
	Branches   int       `json:"branches"`
	Buy        float64   `json:"buy"`
	Sell       float64   `json:"sell"`
	QuotedAt   time.Time `json:"quoted_at"`
	Source     string    `json:"source"`
	SourceName string    `json:"source_name"`
	Stale      bool      `json:"stale"`
	BestBuy    bool      `json:"best_buy"`
	BestSell   bool      `json:"best_sell"`
	// AltSource es la otra fuente que también publica la casa (respaldo).
	AltSource string `json:"alt_source,omitempty"`
}

type BoardSource struct {
	Source   string    `json:"source"`
	Name     string    `json:"name"`
	QuotedAt time.Time `json:"quoted_at"`
	Stale    bool      `json:"stale"`
}

type Board struct {
	Currency   string        `json:"currency"`
	Houses     []BoardRow    `json:"houses"`
	References []BoardRow    `json:"references"`
	BestBuy    *BoardRow     `json:"best_buy,omitempty"`
	BestSell   *BoardRow     `json:"best_sell,omitempty"`
	Sources    []BoardSource `json:"sources"`
	Stale      bool          `json:"stale"`
}

// BuildBoard arma la pizarra de una moneda a partir de las últimas
// cotizaciones guardadas: una fila por casa, cruzando fuentes (si DolarPy y
// Volpe publican la misma casa se usa el dato fresco más reciente y la otra
// queda de respaldo), con la mejor compra y la mejor venta marcadas.
func BuildBoard(currency string, quotes []storage.ExchangeQuote, now time.Time) Board {
	board := Board{Currency: currency, Houses: []BoardRow{}, References: []BoardRow{}, Sources: []BoardSource{}}

	// 1. Una fila por (fuente, casa): la sucursal con menor venta.
	type key struct{ source, house string }
	perSource := map[key]*BoardRow{}
	order := []key{}
	sourceTimes := map[string]time.Time{}
	for _, quote := range quotes {
		if quote.QuotedAt.After(sourceTimes[quote.Source]) {
			sourceTimes[quote.Source] = quote.QuotedAt
		}
		k := key{quote.Source, quote.House}
		row, ok := perSource[k]
		if !ok {
			row = &BoardRow{House: quote.House, Name: quote.HouseName, Source: quote.Source, SourceName: sourceNames[quote.Source]}
			perSource[k] = row
			order = append(order, k)
		}
		row.Branches++
		if row.Branches == 1 || better(quote, row) {
			row.Branch, row.Buy, row.Sell, row.QuotedAt = quote.Branch, quote.Buy, quote.Sell, quote.QuotedAt
		}
	}
	for source, quotedAt := range sourceTimes {
		board.Sources = append(board.Sources, BoardSource{
			Source: source, Name: sourceNames[source], QuotedAt: quotedAt, Stale: now.Sub(quotedAt) > StaleAfter,
		})
	}
	sort.Slice(board.Sources, func(i, j int) bool { return board.Sources[i].Source < board.Sources[j].Source })

	// 2. Cruce de fuentes por casa.
	merged := map[string]*BoardRow{}
	houseOrder := []string{}
	for _, k := range order {
		row := perSource[k]
		row.Stale = now.Sub(row.QuotedAt) > StaleAfter
		current, ok := merged[row.House]
		if !ok {
			copyRow := *row
			merged[row.House] = &copyRow
			houseOrder = append(houseOrder, row.House)
			continue
		}
		if preferred(row, current) {
			alt := current.Source
			*current = *row
			current.AltSource = alt
		} else {
			current.AltSource = row.Source
		}
	}

	// 3. Separar referencias y marcar mejores precios entre datos frescos
	//    (si todo está viejo, entre todos, y la pizarra entera queda marcada).
	for _, house := range houseOrder {
		row := merged[house]
		if referenceHouses[house] {
			board.References = append(board.References, *row)
			continue
		}
		board.Houses = append(board.Houses, *row)
	}
	fresh := 0
	for _, row := range board.Houses {
		if !row.Stale {
			fresh++
		}
	}
	board.Stale = len(board.Houses) > 0 && fresh == 0
	bestBuy, bestSell := -1, -1
	for i, row := range board.Houses {
		if row.Stale && fresh > 0 {
			continue
		}
		if row.Buy > 0 && (bestBuy < 0 || row.Buy > board.Houses[bestBuy].Buy) {
			bestBuy = i
		}
		if row.Sell > 0 && (bestSell < 0 || row.Sell < board.Houses[bestSell].Sell) {
			bestSell = i
		}
	}
	if bestBuy >= 0 {
		board.Houses[bestBuy].BestBuy = true
	}
	if bestSell >= 0 {
		board.Houses[bestSell].BestSell = true
	}
	// Orden por defecto: venta más baja primero (lo que más se consulta).
	sort.SliceStable(board.Houses, func(i, j int) bool {
		a, b := board.Houses[i], board.Houses[j]
		if a.Stale != b.Stale {
			return !a.Stale
		}
		if (a.Sell > 0) != (b.Sell > 0) {
			return a.Sell > 0
		}
		if a.Sell != b.Sell {
			return a.Sell < b.Sell
		}
		return a.Name < b.Name
	})
	for i := range board.Houses {
		if board.Houses[i].BestBuy {
			row := board.Houses[i]
			board.BestBuy = &row
		}
		if board.Houses[i].BestSell {
			row := board.Houses[i]
			board.BestSell = &row
		}
	}
	return board
}

// better elige, entre sucursales de una casa, la de menor venta (y a igual
// venta, la de mayor compra).
func better(quote storage.ExchangeQuote, row *BoardRow) bool {
	if quote.Sell <= 0 {
		return false
	}
	if row.Sell <= 0 || quote.Sell < row.Sell {
		return true
	}
	return quote.Sell == row.Sell && quote.Buy > row.Buy
}

// preferred decide entre dos fuentes de la misma casa: primero la fresca;
// entre iguales, la de dato más reciente.
func preferred(candidate, current *BoardRow) bool {
	if candidate.Stale != current.Stale {
		return !candidate.Stale
	}
	return candidate.QuotedAt.After(current.QuotedAt)
}
