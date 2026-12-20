package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agente-hadoken/backend/internal/market"
	"agente-hadoken/backend/internal/portfolio"
	"agente-hadoken/backend/internal/storage"
)

// Límites de una operación de la cartera.
const (
	maxTxQuantity = 1e15
	maxTxPrice    = 1e12 // en dólares; en guaraníes se multiplica por maxPYGPerUSD
	maxPYGPerUSD  = 1e5
	maxTxNote     = 140
)

// earliestTx es el primer bloque de Bitcoin: ninguna operación cripto es anterior.
var earliestTx = time.Date(2009, 1, 3, 0, 0, 0, 0, time.UTC)

// portfolioRanges son los períodos del gráfico de la cartera, en días (0 = todo).
var portfolioRanges = map[int]bool{7: true, 30: true, 90: true, 365: true, 0: true}

// txView es una operación con el nombre del activo, para la lista.
type txView struct {
	storage.PortfolioTx
	Symbol string  `json:"symbol"`
	Name   string  `json:"name"`
	Image  string  `json:"image"`
	Total  float64 `json:"total"`
}

// bcpRates carga el dólar del BCP desde un poco antes de la primera fecha
// pedida y devuelve la tabla, la tasa de hoy y su fecha.
func (a *API) bcpRates(ctx context.Context, since time.Time) (portfolio.Rates, float64, string, error) {
	from := since.AddDate(0, 0, -10).Format("2006-01-02")
	points, err := a.store.FXHistory(ctx, storage.ProviderBCP, "USD", from)
	if err != nil {
		return portfolio.Rates{}, 0, "", err
	}
	if len(points) == 0 {
		// Si las operaciones son anteriores a todo el histórico, la serie desde
		// esa fecha igual trae todo; si viene vacía es que no hay nada guardado.
		return portfolio.NewRates(nil, market.Asuncion()), 0, "", nil
	}
	last := points[len(points)-1]
	return portfolio.NewRates(points, market.Asuncion()), last.Rate, last.Date, nil
}

func (a *API) portfolio(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	txs, err := a.store.PortfolioTxs(ctx, user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer tu cartera")
		return
	}
	assets, err := a.store.AssetsByIDs(ctx, portfolio.AssetIDs(txs))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer los precios")
		return
	}
	since := time.Now()
	if len(txs) > 0 {
		since = txs[0].ExecutedAt
	}
	rates, usdPYG, rateDate, err := a.bcpRates(ctx, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el dólar del BCP")
		return
	}
	summary := portfolio.Summarize(txs, assets, rates, usdPYG)
	views := make([]txView, len(txs))
	for i := range txs {
		// La lista va de la más nueva a la más vieja.
		tx := txs[len(txs)-1-i]
		asset := assets[tx.AssetID]
		name := asset.Name
		if name == "" {
			name = tx.AssetID
		}
		views[i] = txView{PortfolioTx: tx, Symbol: asset.Symbol, Name: name, Image: asset.Image, Total: tx.Quantity * tx.Price}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"holdings":      summary.Holdings,
		"totals":        summary.Totals,
		"has_pyg":       summary.HasPYG,
		"pyg_approx":    summary.PYGApprox,
		"usd_pyg":       usdPYG,
		"rate_date":     rateDate,
		"transactions":  views,
		"market_source": a.marketSource(),
		"fx_source":     fxProviders[storage.ProviderBCP],
	})
}

func (a *API) marketSource() string {
	if a.syncer == nil {
		return "CoinGecko"
	}
	if source := a.syncer.Status().MarketSource; source != "" {
		return source
	}
	return "CoinGecko"
}

// portfolioHistory devuelve la evolución del valor de la cartera en el período
// pedido, armada con el historial de precios propio y el dólar del BCP.
func (a *API) portfolioHistory(w http.ResponseWriter, r *http.Request) {
	days := 30
	if value := r.URL.Query().Get("days"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || !portfolioRanges[parsed] {
			writeError(w, http.StatusBadRequest, "Período no válido")
			return
		}
		days = parsed
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	txs, err := a.store.PortfolioTxs(ctx, user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer tu cartera")
		return
	}
	now := time.Now().UTC()
	from := time.Time{}
	if days > 0 {
		from = now.AddDate(0, 0, -days)
	}
	start := portfolio.Start(txs, from)
	if start.IsZero() || !start.Before(now) {
		writeJSON(w, http.StatusOK, map[string]any{"items": []portfolio.Point{}, "days": days})
		return
	}
	ids := portfolio.AssetIDs(txs)
	histories := make(map[string][]storage.PricePoint, len(ids))
	for _, id := range ids {
		// Unos días antes del inicio, para tener precio en el primer punto.
		points, err := a.store.History(ctx, id, start.Add(-72*time.Hour))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "No se pudo leer el historial de precios")
			return
		}
		histories[id] = points
	}
	assets, err := a.store.AssetsByIDs(ctx, ids)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer los precios")
		return
	}
	current := make(map[string]float64, len(assets))
	for id, asset := range assets {
		current[id] = asset.Price
	}
	rates, _, _, err := a.bcpRates(ctx, txs[0].ExecutedAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el dólar del BCP")
		return
	}
	points := portfolio.Series(txs, histories, current, rates, start, now, portfolio.Step(now.Sub(start)))
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  points,
		"days":   days,
		"source": "Historial de Hadouken · Precio actual: " + a.marketSource() + " · Dólar: " + fxProviders[storage.ProviderBCP],
	})
}

func (a *API) addPortfolioTx(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AssetID    string  `json:"asset_id"`
		Side       string  `json:"side"`
		Quantity   float64 `json:"quantity"`
		Price      float64 `json:"price"`
		Currency   string  `json:"currency"`
		ExecutedAt string  `json:"executed_at"`
		Note       string  `json:"note"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	tx, message := validTx(body.AssetID, body.Side, body.Quantity, body.Price, body.Currency, body.ExecutedAt, body.Note, time.Now())
	if message != "" {
		writeError(w, http.StatusBadRequest, message)
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	if tx.Currency == storage.CurrencyPYG {
		// Para pasar el precio a dólares hace falta al menos una tasa del BCP.
		rates, _, _, err := a.bcpRates(ctx, tx.ExecutedAt)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "No se pudo leer el dólar del BCP")
			return
		}
		if rates.Empty() {
			writeError(w, http.StatusConflict, "Todavía no tenemos el dólar del BCP para convertir guaraníes; cargá el precio en dólares")
			return
		}
	}
	if tx.Side == storage.SideSell {
		txs, err := a.store.PortfolioTxs(ctx, user)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "No se pudo leer tu cartera")
			return
		}
		tx.ID = math.MaxInt64 // a igual fecha, la nueva va última
		if err := portfolio.Validate(append(txs, tx)); err != nil {
			writeError(w, http.StatusConflict, "No podés vender más de lo que tenías en esa fecha")
			return
		}
		tx.ID = 0
	}
	saved, err := a.store.AddPortfolioTx(ctx, user, tx)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		writeError(w, http.StatusNotFound, "No existe ese activo")
	case errors.Is(err, storage.ErrTooManyTx):
		writeError(w, http.StatusConflict, "Llegaste al máximo de operaciones de la cartera")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "No se pudo guardar la operación")
	default:
		writeJSON(w, http.StatusCreated, saved)
	}
}

// validTx revisa los datos de una operación y devuelve el motivo si no sirven.
func validTx(assetID, side string, quantity, price float64, currency, executedAt, note string, now time.Time) (storage.PortfolioTx, string) {
	assetID = strings.TrimSpace(assetID)
	note = strings.TrimSpace(note)
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		currency = storage.CurrencyUSD
	}
	maxPrice := float64(maxTxPrice)
	if currency == storage.CurrencyPYG {
		maxPrice *= maxPYGPerUSD
	}
	switch {
	case currency != storage.CurrencyUSD && currency != storage.CurrencyPYG:
		return storage.PortfolioTx{}, "Elegí dólares o guaraníes para el precio"
	case assetID == "" || len(assetID) > 120:
		return storage.PortfolioTx{}, "Elegí un activo"
	case side != storage.SideBuy && side != storage.SideSell:
		return storage.PortfolioTx{}, "Elegí compra o venta"
	case math.IsNaN(quantity) || quantity <= 0 || quantity > maxTxQuantity:
		return storage.PortfolioTx{}, "Revisá la cantidad: tiene que ser mayor que cero"
	case math.IsNaN(price) || price < 0 || price > maxPrice:
		return storage.PortfolioTx{}, "Revisá el precio por unidad"
	case utf8.RuneCountInString(note) > maxTxNote:
		return storage.PortfolioTx{}, "La nota puede tener hasta 140 caracteres"
	}
	at, err := time.Parse(time.RFC3339, executedAt)
	if err != nil {
		return storage.PortfolioTx{}, "Revisá la fecha de la operación"
	}
	if at.After(now.Add(5 * time.Minute)) {
		return storage.PortfolioTx{}, "La fecha no puede ser futura"
	}
	if at.Before(earliestTx) {
		return storage.PortfolioTx{}, "La fecha es anterior a la primera criptomoneda"
	}
	return storage.PortfolioTx{AssetID: assetID, Side: side, Quantity: quantity, Price: price,
		Currency: currency, ExecutedAt: at.UTC(), Note: note}, ""
}

func (a *API) deletePortfolioTx(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "Operación no válida")
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	txs, err := a.store.PortfolioTxs(ctx, user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer tu cartera")
		return
	}
	rest := make([]storage.PortfolioTx, 0, len(txs))
	found := false
	for _, tx := range txs {
		if tx.ID == id {
			found = true
			continue
		}
		rest = append(rest, tx)
	}
	if !found {
		writeError(w, http.StatusNotFound, "No existe esa operación")
		return
	}
	// Borrar una compra no puede dejar una venta posterior sin respaldo.
	if err := portfolio.Validate(rest); err != nil {
		writeError(w, http.StatusConflict, "Primero borrá las ventas posteriores de ese activo")
		return
	}
	if err := a.store.DeletePortfolioTx(ctx, user, id); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeError(w, http.StatusNotFound, "No existe esa operación")
			return
		}
		writeError(w, http.StatusInternalServerError, "No se pudo borrar la operación")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
