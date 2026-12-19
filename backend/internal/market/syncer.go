package market

import (
	"context"
	"fmt"
	"sync"
	"time"

	"agente-hadoken/backend/internal/config"
	"agente-hadoken/backend/internal/storage"
)

type Status struct {
	CoinGeckoConfigured bool       `json:"coingecko_configured"`
	MarketLastAttempt   *time.Time `json:"market_last_attempt,omitempty"`
	MarketLastSuccess   *time.Time `json:"market_last_success,omitempty"`
	MarketError         string     `json:"market_error,omitempty"`
	MarketAssets        int        `json:"market_assets"`
	MarketComplete      bool       `json:"market_complete"`
	MarketSource        string     `json:"market_source,omitempty"`
	FXLastSuccess       *time.Time `json:"fx_last_success,omitempty"`
	FXError             string     `json:"fx_error,omitempty"`
	FearGreed           *FearGreed `json:"fear_greed,omitempty"`
	RefreshSeconds      int        `json:"refresh_seconds"`
	// Guaraní
	BCPLastSuccess  *time.Time              `json:"bcp_last_success,omitempty"`
	BCPError        string                  `json:"bcp_error,omitempty"`
	ExchangeSources map[string]SourceStatus `json:"exchange_sources"`
	ExchangeMinutes int                     `json:"exchange_refresh_minutes"`
}

// SourceStatus es el estado de la última lectura de una fuente de casas de cambio.
type SourceStatus struct {
	LastAttempt *time.Time `json:"last_attempt,omitempty"`
	LastSuccess *time.Time `json:"last_success,omitempty"`
	Error       string     `json:"error,omitempty"`
	Quotes      int        `json:"quotes"`
}

// VolpeCurrencies son las monedas que se leen de Volpe en cada vuelta.
var VolpeCurrencies = []string{"USD", "BRL", "ARS", "EUR"}

type Syncer struct {
	store       *storage.Store
	cfg         config.Config
	coinGecko   *CoinGeckoClient
	binance     *BinanceClient
	frankfurter *FrankfurterClient
	fearGreed   *FearGreedClient
	bcp         *BCPClient
	dolarPy     *DolarPyClient
	volpe       *VolpeClient
	criptoYa    *CriptoYaClient
	mu          sync.RWMutex
	status      Status
}

func NewSyncer(store *storage.Store, cfg config.Config) *Syncer {
	baseURL := cfg.CoinGeckoAPIBase
	if cfg.CoinGeckoAPIKey == "" {
		baseURL = "https://api.coingecko.com/api/v3"
	}
	return &Syncer{
		store:       store,
		cfg:         cfg,
		coinGecko:   NewCoinGeckoClient(baseURL, cfg.CoinGeckoAPIKey),
		binance:     NewBinanceClient("https://api.binance.com"),
		frankfurter: NewFrankfurterClient(cfg.FrankfurterAPIBase),
		fearGreed:   NewFearGreedClient(cfg.FearGreedAPIBase),
		bcp:         NewBCPClient(cfg.FrankfurterV2Base),
		dolarPy:     NewDolarPyClient(cfg.DolarPyAPIBase),
		volpe:       NewVolpeClient(cfg.VolpeAPIBase),
		criptoYa:    NewCriptoYaClient(cfg.CriptoYaAPIBase),
		status: Status{
			CoinGeckoConfigured: true,
			RefreshSeconds:      int(cfg.MarketRefresh.Seconds()),
			ExchangeSources:     map[string]SourceStatus{},
			ExchangeMinutes:     int(cfg.ExchangeRefresh.Minutes()),
		},
	}
}

func (s *Syncer) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	status := s.status
	status.ExchangeSources = make(map[string]SourceStatus, len(s.status.ExchangeSources))
	for key, value := range s.status.ExchangeSources {
		status.ExchangeSources[key] = value
	}
	return status
}

func (s *Syncer) Start(ctx context.Context) {
	if removed, err := s.store.RemoveFallbackDuplicates(ctx); err != nil {
		_ = s.store.Log(ctx, "error", "duplicate_cleanup_failed", "No se pudieron depurar activos duplicados")
	} else if removed > 0 {
		_ = s.store.Log(ctx, "info", "duplicate_cleanup", fmt.Sprintf("Se depuraron %d activos duplicados del respaldo Binance", removed))
	}

	marketTicker := time.NewTicker(s.cfg.MarketRefresh)
	fxTicker := time.NewTicker(24 * time.Hour)
	cleanupTicker := time.NewTicker(24 * time.Hour)
	indicatorTicker := time.NewTicker(time.Hour)
	// El BCP publica una vez por día hábil; se consulta cada 6 h para tomarlo temprano.
	bcpTicker := time.NewTicker(6 * time.Hour)
	exchangeTicker := time.NewTicker(s.cfg.ExchangeRefresh)
	go func() {
		// Guaraní en su propia goroutine: no espera a CoinGecko ni lo demora.
		s.syncBCP(ctx)
		s.syncExchanges(ctx)
		defer bcpTicker.Stop()
		defer exchangeTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-bcpTicker.C:
				s.syncBCP(ctx)
			case <-exchangeTicker.C:
				s.syncExchanges(ctx)
			}
		}
	}()
	go func() {
		// La primera sincronización corre en segundo plano para que el servidor
		// HTTP (y el health check) respondan de inmediato al arrancar.
		s.syncFX(ctx)
		s.syncFearGreed(ctx)
		s.syncMarkets(ctx)
		defer indicatorTicker.Stop()
		defer marketTicker.Stop()
		defer fxTicker.Stop()
		defer cleanupTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-marketTicker.C:
				s.syncMarkets(ctx)
			case <-fxTicker.C:
				s.syncFX(ctx)
			case <-indicatorTicker.C:
				s.syncFearGreed(ctx)
			case <-cleanupTicker.C:
				if err := s.store.CleanupHistory(ctx, time.Now().Add(-s.cfg.HistoryRetention)); err != nil {
					_ = s.store.Log(ctx, "error", "history_cleanup_failed", "No se pudo limpiar el historial local")
				}
				if err := s.store.CleanupExchangeQuotes(ctx, time.Now().AddDate(-1, 0, 0)); err != nil {
					_ = s.store.Log(ctx, "error", "exchange_cleanup_failed", "No se pudo limpiar el historial de casas de cambio")
				}
			}
		}
	}()
}

func (s *Syncer) syncMarkets(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, s.cfg.MarketRefresh-time.Second)
	defer cancel()
	now := time.Now().UTC()
	s.mu.Lock()
	s.status.MarketLastAttempt = &now
	s.status.MarketError = ""
	s.status.MarketComplete = false
	s.mu.Unlock()

	source := "CoinGecko"
	if s.cfg.CoinGeckoAPIKey != "" {
		source = "CoinGecko Pro"
	}
	total, complete, err := s.fetchMarketPages(ctx, now)
	if err == nil && total > 0 {
		if clearErr := s.store.ClearStaleRanks(ctx, now); clearErr != nil {
			_ = s.store.Log(ctx, "warning", "rank_cleanup_failed", "No se pudieron depurar rankings viejos")
		}
	}
	if err != nil && total > 0 {
		// Algunas páginas se guardaron antes del error (típicamente HTTP 429):
		// se conserva lo obtenido en vez de mezclarlo con otra fuente.
		_ = s.store.Log(ctx, "warning", "coingecko_partial", fmt.Sprintf("CoinGecko interrumpido tras %d activos: %s", total, err.Error()))
		err = nil
		complete = false
	}
	if err != nil {
		// Fallback a Binance si CoinGecko falla por completo
		_ = s.store.Log(ctx, "warning", "coingecko_failed", fmt.Sprintf("CoinGecko falló: %s. Intentando Binance...", err.Error()))
		source = "Binance"
		total, complete, err = s.fetchBinanceMarkets(ctx, now)
	}
	if err != nil {
		s.mu.Lock()
		s.status.MarketError = err.Error()
		s.status.MarketAssets = total
		s.mu.Unlock()
		_ = s.store.Log(ctx, "error", "market_sync_failed", fmt.Sprintf("Sincronización cripto fallida (todas las APIs): %s", err.Error()))
		return
	}
	s.mu.Lock()
	s.status.MarketLastSuccess = &now
	s.status.MarketAssets = total
	s.status.MarketComplete = complete
	s.status.MarketSource = source
	s.mu.Unlock()
	message := fmt.Sprintf("Cotizaciones cripto actualizadas desde %s: %d activos", source, total)
	if !complete {
		message += " (alcanzó el límite de páginas configurado)"
	}
	_ = s.store.Log(ctx, "info", "market_sync_completed", message)
}

func (s *Syncer) fetchMarketPages(ctx context.Context, recordedAt time.Time) (int, bool, error) {
	total := 0
	for page := 1; page <= 1000; page++ {
		if s.cfg.CoinGeckoMaxPages > 0 && page > s.cfg.CoinGeckoMaxPages {
			return total, false, nil
		}
		assets, err := s.coinGecko.Markets(ctx, page)
		if err != nil {
			return total, false, err
		}
		if len(assets) == 0 {
			return total, true, nil
		}
		if err := s.store.SaveAssets(ctx, assets, recordedAt); err != nil {
			return total, false, fmt.Errorf("guardar página %d de mercado: %w", page, err)
		}
		total += len(assets)
		if len(assets) < 250 {
			return total, true, nil
		}
	}
	return total, false, fmt.Errorf("se alcanzó el límite de seguridad de 1000 páginas")
}

func (s *Syncer) fetchBinanceMarkets(ctx context.Context, recordedAt time.Time) (int, bool, error) {
	assets, err := s.binance.Markets(ctx)
	if err != nil {
		return 0, false, err
	}
	if len(assets) == 0 {
		return 0, true, nil
	}
	if err := s.store.MergeFallbackAssets(ctx, assets, recordedAt); err != nil {
		return 0, false, fmt.Errorf("guardar activos Binance: %w", err)
	}
	return len(assets), true, nil
}

func (s *Syncer) syncFX(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	response, err := s.frankfurter.Latest(ctx)
	if err != nil {
		s.mu.Lock()
		s.status.FXError = err.Error()
		s.mu.Unlock()
		_ = s.store.Log(ctx, "error", "fx_sync_failed", err.Error())
		return
	}
	if err := s.store.SaveFX(ctx, response); err != nil {
		s.mu.Lock()
		s.status.FXError = "No se pudieron guardar los tipos de cambio"
		s.mu.Unlock()
		_ = s.store.Log(ctx, "error", "fx_storage_failed", "No se pudieron guardar los tipos de cambio")
		return
	}
	now := time.Now().UTC()
	s.mu.Lock()
	s.status.FXLastSuccess = &now
	s.status.FXError = ""
	s.mu.Unlock()
	_ = s.store.Log(ctx, "info", "fx_sync_completed", fmt.Sprintf("Tipos de cambio diarios actualizados para %d monedas", len(response)))
}

func (s *Syncer) syncFearGreed(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	value, err := s.fearGreed.Latest(ctx)
	if err != nil {
		_ = s.store.Log(ctx, "warning", "fear_greed_failed", err.Error())
		return
	}
	s.mu.Lock()
	s.status.FearGreed = &value
	s.mu.Unlock()
}

// BCPHistoryDays es cuánto histórico del BCP se carga la primera vez.
const BCPHistoryDays = 400

func (s *Syncer) syncBCP(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	from := ""
	if days, err := s.store.FXDays(ctx, storage.ProviderBCP, "USD"); err == nil && days < 200 {
		from = time.Now().In(asuncion).AddDate(0, 0, -BCPHistoryDays).Format("2006-01-02")
	}
	rates, err := s.bcp.Rates(ctx, from)
	if err == nil {
		err = s.store.SaveFX(ctx, rates)
	}
	if err != nil {
		s.mu.Lock()
		s.status.BCPError = err.Error()
		s.mu.Unlock()
		_ = s.store.Log(ctx, "error", "bcp_sync_failed", "Guaraní BCP: "+err.Error())
		return
	}
	now := time.Now().UTC()
	s.mu.Lock()
	s.status.BCPLastSuccess = &now
	s.status.BCPError = ""
	s.mu.Unlock()
	message := fmt.Sprintf("Guaraní BCP actualizado: %d tasas", len(rates))
	if from != "" {
		message += " (con histórico desde " + from + ")"
	}
	_ = s.store.Log(ctx, "info", "bcp_sync_completed", message)
}

// syncExchanges lee las tres fuentes de casas de cambio. Cada una falla por
// separado: si DolarPy no responde, Volpe sigue sirviendo de respaldo.
func (s *Syncer) syncExchanges(parent context.Context) {
	s.syncExchangeSource(parent, SourceDolarPy, func(ctx context.Context) ([]storage.ExchangeQuote, error) {
		return s.dolarPy.Quotes(ctx)
	})
	s.syncExchangeSource(parent, SourceVolpe, func(ctx context.Context) ([]storage.ExchangeQuote, error) {
		all := []storage.ExchangeQuote{}
		var firstErr error
		for _, currency := range VolpeCurrencies {
			quotes, err := s.volpe.Quotes(ctx, currency)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			all = append(all, quotes...)
		}
		if len(all) == 0 {
			return nil, firstErr
		}
		return all, nil
	})
	s.syncExchangeSource(parent, SourceCriptoYa, func(ctx context.Context) ([]storage.ExchangeQuote, error) {
		return s.criptoYa.Quotes(ctx)
	})
}

func (s *Syncer) syncExchangeSource(parent context.Context, source string, fetch func(context.Context) ([]storage.ExchangeQuote, error)) {
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	now := time.Now().UTC()
	quotes, err := fetch(ctx)
	if err == nil {
		err = s.store.SaveExchangeQuotes(ctx, quotes, now)
	}
	s.mu.Lock()
	status := s.status.ExchangeSources[source]
	status.LastAttempt = &now
	if err != nil {
		status.Error = err.Error()
	} else {
		status.Error = ""
		status.LastSuccess = &now
		status.Quotes = len(quotes)
	}
	s.status.ExchangeSources[source] = status
	s.mu.Unlock()
	if err != nil {
		_ = s.store.Log(ctx, "warning", "exchange_sync_failed", sourceNames[source]+": "+err.Error())
	}
}
