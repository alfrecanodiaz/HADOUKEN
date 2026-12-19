package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agente-hadoken/backend/internal/storage"
)

// Historial largo de cada moneda (docs/PLAN.md fase 5). La carga inicial sale
// del plan gratis de CoinGecko (/coins/{id}/market_chart) y, si CoinGecko
// limita o no tiene el activo, de las velas públicas de Binance (/api/v3/klines).
const (
	HistorySourceCoinGecko = "coingecko"
	HistorySourceBinance   = "binance"
	// HistoryDays es cuánto historial se carga: el plan Demo de CoinGecko
	// limita los datos históricos al último año.
	HistoryDays = 365
	// hourlyDays es el tramo que CoinGecko devuelve por hora (2 a 90 días).
	hourlyDays = 90
)

// ErrRateLimited indica que la fuente respondió HTTP 429.
var ErrRateLimited = errors.New("la fuente limitó las llamadas (HTTP 429)")

// statusError es una respuesta HTTP distinta de 200.
type statusError struct {
	source string
	code   int
}

func (e *statusError) Error() string { return fmt.Sprintf("%s respondió HTTP %d", e.source, e.code) }

func (e *statusError) Is(target error) bool {
	return target == ErrRateLimited && e.code == http.StatusTooManyRequests
}

func fetchJSON(ctx context.Context, client *http.Client, endpoint, source string, headers map[string]string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("crear solicitud %s: %w", source, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "hadouken/1.0 (+tablero de mercado)")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("consultar %s: %w", source, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, &statusError{source: source, code: response.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("leer respuesta de %s: %w", source, err)
	}
	return body, nil
}

// CoinGeckoChartClient lee /coins/{id}/market_chart. Sin clave usa la API
// pública sin clave (~5 llamadas por minuto, compartidas por IP); con una
// clave Demo gratis usa x-cg-demo-api-key; con una Pro, x-cg-pro-api-key.
type CoinGeckoChartClient struct {
	baseURL   string
	keyHeader string
	apiKey    string
	client    *http.Client
}

// NewCoinGeckoChartClient elige la API según las claves que haya.
func NewCoinGeckoChartClient(proBase, proKey, demoKey string) *CoinGeckoChartClient {
	c := &CoinGeckoChartClient{baseURL: "https://api.coingecko.com/api/v3", client: &http.Client{Timeout: 30 * time.Second}}
	switch {
	case proKey != "":
		c.baseURL, c.keyHeader, c.apiKey = strings.TrimRight(proBase, "/"), "x-cg-pro-api-key", proKey
	case demoKey != "":
		c.keyHeader, c.apiKey = "x-cg-demo-api-key", demoKey
	}
	return c
}

// Plan describe la API en uso, para los eventos y la documentación.
func (c *CoinGeckoChartClient) Plan() string {
	switch c.keyHeader {
	case "x-cg-pro-api-key":
		return "Pro"
	case "x-cg-demo-api-key":
		return "Demo"
	}
	return "pública sin clave"
}

// Chart devuelve el precio en USD de los últimos days días. CoinGecko decide
// la granularidad: por hora de 2 a 90 días y diaria (00:00 UTC) de 91 en adelante.
func (c *CoinGeckoChartClient) Chart(ctx context.Context, id string, days int) ([]storage.PricePoint, error) {
	endpoint := fmt.Sprintf("%s/coins/%s/market_chart?vs_currency=usd&days=%d", c.baseURL, url.PathEscape(id), days)
	if days > hourlyDays {
		endpoint += "&interval=daily"
	}
	headers := map[string]string{}
	if c.keyHeader != "" {
		headers[c.keyHeader] = c.apiKey
	}
	body, err := fetchJSON(ctx, c.client, endpoint, "CoinGecko", headers)
	if err != nil {
		return nil, err
	}
	return ParseCoinGeckoChart(body)
}

// ParseCoinGeckoChart lee la lista prices: pares [milisegundos, precio].
func ParseCoinGeckoChart(body []byte) ([]storage.PricePoint, error) {
	var data struct {
		Prices [][2]float64 `json:"prices"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("decodificar market_chart de CoinGecko: %w", err)
	}
	points := make([]storage.PricePoint, 0, len(data.Prices))
	for _, pair := range data.Prices {
		if pair[0] <= 0 || pair[1] <= 0 || math.IsNaN(pair[1]) {
			continue
		}
		points = append(points, storage.PricePoint{At: time.UnixMilli(int64(pair[0])).UTC(), Price: pair[1]})
	}
	if len(points) == 0 {
		return nil, fmt.Errorf("CoinGecko no devolvió precios")
	}
	return points, nil
}

// BinanceKlinesClient lee velas públicas de Binance (sin clave). Por defecto
// usa data-api.binance.vision, el dominio de Binance solo para datos de mercado.
type BinanceKlinesClient struct {
	baseURL string
	client  *http.Client
}

func NewBinanceKlinesClient(baseURL string) *BinanceKlinesClient {
	return &BinanceKlinesClient{baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: 30 * time.Second}}
}

// Klines devuelve hasta limit cierres del par symbol+USDT con intervalo "1h" o
// "1d" que terminan antes de end (cero: ahora). Cada punto queda en la hora de
// cierre de la vela. Binance admite hasta 1000 velas por llamada.
func (c *BinanceKlinesClient) Klines(ctx context.Context, symbol, interval string, limit int, end time.Time) ([]storage.PricePoint, error) {
	query := url.Values{}
	query.Set("symbol", strings.ToUpper(symbol)+"USDT")
	query.Set("interval", interval)
	query.Set("limit", strconv.Itoa(limit))
	if !end.IsZero() {
		query.Set("endTime", strconv.FormatInt(end.UnixMilli(), 10))
	}
	body, err := fetchJSON(ctx, c.client, c.baseURL+"/api/v3/klines?"+query.Encode(), "Binance", nil)
	if err != nil {
		return nil, err
	}
	return ParseBinanceKlines(body)
}

// ParseBinanceKlines lee velas [apertura, abre, máx, mín, cierre, volumen, cierre_ms, …].
// Se toma el cierre en la hora en que termina la vela (cierre_ms + 1 ms).
func ParseBinanceKlines(body []byte) ([]storage.PricePoint, error) {
	var rows [][]json.RawMessage
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("decodificar velas de Binance: %w", err)
	}
	now := time.Now()
	points := make([]storage.PricePoint, 0, len(rows))
	for _, row := range rows {
		if len(row) < 7 {
			continue
		}
		var closeText string
		var closeTime int64
		if json.Unmarshal(row[4], &closeText) != nil || json.Unmarshal(row[6], &closeTime) != nil {
			continue
		}
		price, err := strconv.ParseFloat(closeText, 64)
		at := time.UnixMilli(closeTime + 1).UTC()
		if err != nil || price <= 0 || at.After(now) {
			continue // la vela en curso todavía no cerró
		}
		points = append(points, storage.PricePoint{At: at, Price: price})
	}
	if len(points) == 0 {
		return nil, fmt.Errorf("Binance no devolvió velas")
	}
	return points, nil
}
