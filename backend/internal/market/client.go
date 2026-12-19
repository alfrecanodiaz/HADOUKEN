package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agente-hadoken/backend/internal/storage"
)

type CoinGeckoClient struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

type marketAsset struct {
	ID            string    `json:"id"`
	Symbol        string    `json:"symbol"`
	Name          string    `json:"name"`
	Image         string    `json:"image"`
	MarketCapRank int       `json:"market_cap_rank"`
	CurrentPrice  float64   `json:"current_price"`
	MarketCap     float64   `json:"market_cap"`
	TotalVolume   float64   `json:"total_volume"`
	High24h       float64   `json:"high_24h"`
	Low24h        float64   `json:"low_24h"`
	Change1h      float64   `json:"price_change_percentage_1h_in_currency"`
	Change24h     float64   `json:"price_change_percentage_24h"`
	Change7d      float64   `json:"price_change_percentage_7d_in_currency"`
	LastUpdated   time.Time `json:"last_updated"`
	SparklineIn7d struct {
		Price []float64 `json:"price"`
	} `json:"sparkline_in_7d"`
}

func NewCoinGeckoClient(baseURL, apiKey string) *CoinGeckoClient {
	return &CoinGeckoClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		client:  &http.Client{Timeout: 40 * time.Second},
	}
}

func (c *CoinGeckoClient) Markets(ctx context.Context, page int) ([]storage.Asset, error) {
	endpoint, err := url.Parse(c.baseURL + "/coins/markets")
	if err != nil {
		return nil, fmt.Errorf("URL CoinGecko inválida")
	}
	query := endpoint.Query()
	query.Set("vs_currency", "usd")
	query.Set("order", "market_cap_desc")
	query.Set("per_page", "250")
	query.Set("page", strconv.Itoa(page))
	query.Set("sparkline", "true")
	query.Set("price_change_percentage", "1h,24h,7d")
	endpoint.RawQuery = query.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("crear solicitud CoinGecko: %w", err)
	}
	if c.apiKey != "" {
		request.Header.Set("x-cg-pro-api-key", c.apiKey)
	}
	request.Header.Set("Accept", "application/json")

	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("consultar CoinGecko: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CoinGecko respondió HTTP %d", response.StatusCode)
	}

	var data []marketAsset
	if err := json.NewDecoder(response.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("decodificar respuesta CoinGecko: %w", err)
	}
	assets := make([]storage.Asset, 0, len(data))
	for _, item := range data {
		if item.ID == "" || item.CurrentPrice <= 0 {
			continue
		}
		assets = append(assets, storage.Asset{
			ID:            item.ID,
			Symbol:        strings.ToUpper(item.Symbol),
			Name:          item.Name,
			Image:         item.Image,
			Rank:          item.MarketCapRank,
			Price:         item.CurrentPrice,
			MarketCap:     item.MarketCap,
			Volume24h:     item.TotalVolume,
			High24h:       item.High24h,
			Low24h:        item.Low24h,
			Change1h:      item.Change1h,
			Change24h:     item.Change24h,
			Change7d:      item.Change7d,
			LastUpdated:   item.LastUpdated,
			SparklineIn7d: item.SparklineIn7d.Price,
		})
	}
	return assets, nil
}

type BinanceClient struct {
	baseURL string
	client  *http.Client
}

type binanceTicker struct {
	Symbol             string `json:"symbol"`
	LastPrice          string `json:"lastPrice"`
	PriceChangePercent string `json:"priceChangePercent"`
	HighPrice          string `json:"highPrice"`
	LowPrice           string `json:"lowPrice"`
	Volume             string `json:"volume"`
	QuoteVolume        string `json:"quoteVolume"`
	OpenTime           int64  `json:"openTime"`
	CloseTime          int64  `json:"closeTime"`
}

func NewBinanceClient(baseURL string) *BinanceClient {
	return &BinanceClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 40 * time.Second},
	}
}

func (c *BinanceClient) Markets(ctx context.Context) ([]storage.Asset, error) {
	endpoint, err := url.Parse(c.baseURL + "/api/v3/ticker/24hr")
	if err != nil {
		return nil, fmt.Errorf("URL Binance inválida")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("crear solicitud Binance: %w", err)
	}
	request.Header.Set("Accept", "application/json")

	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("consultar Binance: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Binance respondió HTTP %d", response.StatusCode)
	}

	var data []binanceTicker
	if err := json.NewDecoder(response.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("decodificar respuesta Binance: %w", err)
	}

	assets := make([]storage.Asset, 0, len(data))
	rank := 0
	for _, item := range data {
		// Solo pares con USDT como cotización
		if !strings.HasSuffix(item.Symbol, "USDT") {
			continue
		}
		rank++

		symbol := strings.TrimSuffix(item.Symbol, "USDT")
		if symbol == "" {
			continue
		}

		lastPrice, err := strconv.ParseFloat(item.LastPrice, 64)
		if err != nil || lastPrice <= 0 {
			continue
		}
		change24h, _ := strconv.ParseFloat(item.PriceChangePercent, 64)
		high24h, _ := strconv.ParseFloat(item.HighPrice, 64)
		low24h, _ := strconv.ParseFloat(item.LowPrice, 64)
		volume24h, _ := strconv.ParseFloat(item.QuoteVolume, 64)

		assets = append(assets, storage.Asset{
			ID:            strings.ToLower(symbol),
			Symbol:        strings.ToUpper(symbol),
			Name:          symbol,
			Image:         "",
			Rank:          0, // Binance no publica ranking por capitalización
			Price:         lastPrice,
			MarketCap:     0,
			Volume24h:     volume24h,
			High24h:       high24h,
			Low24h:        low24h,
			Change1h:      0,
			Change24h:     change24h,
			Change7d:      0,
			LastUpdated:   time.Unix(item.CloseTime/1000, 0),
			SparklineIn7d: nil,
		})

		if rank >= 250 {
			break
		}
	}
	return assets, nil
}

type FrankfurterClient struct {
	baseURL string
	client  *http.Client
}

type fxResponse struct {
	Date  string             `json:"date"`
	Base  string             `json:"base"`
	Rates map[string]float64 `json:"rates"`
}

func NewFrankfurterClient(baseURL string) *FrankfurterClient {
	return &FrankfurterClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *FrankfurterClient) Latest(ctx context.Context) ([]storage.FXRate, error) {
	endpoint, err := url.Parse(c.baseURL + "/latest")
	if err != nil {
		return nil, fmt.Errorf("URL Frankfurter inválida")
	}
	query := endpoint.Query()
	query.Set("from", "USD")
	query.Set("to", "EUR,BRL,GBP,JPY,CHF,CAD,AUD")
	endpoint.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("crear solicitud Frankfurter: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("consultar Frankfurter: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Frankfurter respondió HTTP %d", response.StatusCode)
	}
	var data fxResponse
	if err := json.NewDecoder(response.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("decodificar respuesta Frankfurter: %w", err)
	}
	if data.Base == "" || len(data.Rates) == 0 {
		return nil, fmt.Errorf("Frankfurter devolvió una respuesta vacía")
	}
	updatedAt := time.Now().UTC()
	rates := make([]storage.FXRate, 0, len(data.Rates))
	for currency, rate := range data.Rates {
		if rate <= 0 {
			continue
		}
		rates = append(rates, storage.FXRate{
			Provider:  storage.ProviderECB,
			Base:      data.Base,
			Currency:  currency,
			Rate:      rate,
			RateDate:  data.Date,
			UpdatedAt: updatedAt,
		})
	}
	if len(rates) == 0 {
		return nil, fmt.Errorf("Frankfurter devolvió cotizaciones incompletas")
	}
	return rates, nil
}

// FearGreedClient consulta el índice de miedo y codicia de alternative.me
// (gratuito, pide atribución visible).
type FearGreedClient struct {
	baseURL string
	client  *http.Client
}

type FearGreed struct {
	Value          int       `json:"value"`
	Classification string    `json:"classification"`
	Label          string    `json:"label"`
	Source         string    `json:"source"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func NewFearGreedClient(baseURL string) *FearGreedClient {
	return &FearGreedClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

var fearGreedLabels = map[string]string{
	"Extreme Fear":  "Miedo extremo",
	"Fear":          "Miedo",
	"Neutral":       "Neutral",
	"Greed":         "Codicia",
	"Extreme Greed": "Codicia extrema",
}

func (c *FearGreedClient) Latest(ctx context.Context) (FearGreed, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/fng/?limit=1", nil)
	if err != nil {
		return FearGreed{}, fmt.Errorf("crear solicitud de miedo y codicia: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return FearGreed{}, fmt.Errorf("consultar miedo y codicia: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return FearGreed{}, fmt.Errorf("alternative.me respondió HTTP %d", response.StatusCode)
	}
	var data struct {
		Data []struct {
			Value          string `json:"value"`
			Classification string `json:"value_classification"`
			Timestamp      string `json:"timestamp"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(&data); err != nil {
		return FearGreed{}, fmt.Errorf("decodificar miedo y codicia: %w", err)
	}
	if len(data.Data) == 0 {
		return FearGreed{}, fmt.Errorf("alternative.me devolvió una respuesta vacía")
	}
	item := data.Data[0]
	value, err := strconv.Atoi(item.Value)
	if err != nil || value < 0 || value > 100 {
		return FearGreed{}, fmt.Errorf("valor de miedo y codicia inválido")
	}
	result := FearGreed{
		Value:          value,
		Classification: item.Classification,
		Label:          fearGreedLabels[item.Classification],
		Source:         "alternative.me",
		UpdatedAt:      time.Now().UTC(),
	}
	if result.Label == "" {
		result.Label = item.Classification
	}
	if seconds, err := strconv.ParseInt(item.Timestamp, 10, 64); err == nil {
		result.UpdatedAt = time.Unix(seconds, 0).UTC()
	}
	return result, nil
}
