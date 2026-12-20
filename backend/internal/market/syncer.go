package market

import (
	"context"
	"fmt"
	"log/slog"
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
	// WorkerRole es "leader" si esta instancia sincroniza o "standby" si otra
	// tiene el lock de los workers (solo pasa con Postgres y varias instancias).
	WorkerRole string `json:"worker_role"`
	// History es la carga del historial largo (fase 5).
	History HistoryStatus `json:"history"`
}

// workerLockName identifica el advisory lock de los workers en Postgres.
const workerLockName = "hadouken:workers"

// lockRetry es cada cuánto una instancia en espera reintenta tomar el lock y
// cada cuánto el líder confirma que lo sigue teniendo.
var lockRetry = 30 * time.Second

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
	chart       *CoinGeckoChartClient
	klines      *BinanceKlinesClient
	// alerts evalúa las alertas después de cada sincronización (fase 6); puede ser nil.
	alerts AlertWorker
	// coinGeckoPausedUntil frena la carga del historial tras un HTTP 429.
	coinGeckoPausedUntil time.Time
	mu                   sync.RWMutex
	status               Status
}

func NewSyncer(store *storage.Store, cfg config.Config) *Syncer {
	baseURL := cfg.CoinGeckoAPIBase
	if cfg.CoinGeckoAPIKey == "" {
		baseURL = "https://api.coingecko.com/api/v3"
	}
	chart := NewCoinGeckoChartClient(cfg.CoinGeckoAPIBase, cfg.CoinGeckoAPIKey, cfg.CoinGeckoDemoAPIKey)
	return &Syncer{
		chart:       chart,
		klines:      NewBinanceKlinesClient(cfg.BinanceAPIBase),
		store:       store,
		cfg:         cfg,
		coinGecko:   NewCoinGeckoClient(baseURL, cfg.CoinGeckoAPIKey),
		binance:     NewBinanceClient(cfg.BinanceAPIBase),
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
			WorkerRole:          "standby",
			History:             HistoryStatus{Plan: chart.Plan()},
		},
	}
}

// AlertWorker es lo que el syncer necesita de las alertas (internal/alerts):
// evaluarlas tras cada sincronización y atender el bot de Telegram. Corre
// dentro del lock de los workers, así que con varias instancias lo hace una.
type AlertWorker interface {
	Evaluate(ctx context.Context, kind string)
	RunTelegram(ctx context.Context)
	CleanupEvents(ctx context.Context)
}

// SetAlerts conecta las alertas. Se llama antes de Start.
func (s *Syncer) SetAlerts(alerts AlertWorker) {
	s.alerts = alerts
}

func (s *Syncer) evaluateAlerts(ctx context.Context, kind string) {
	if s.alerts != nil && ctx.Err() == nil {
		s.alerts.Evaluate(ctx, kind)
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

// Start lanza las sincronizaciones en segundo plano. Antes toma el lock de los
// workers: si otra instancia lo tiene, esta queda en espera y reintenta, así
// nunca sincronizan dos a la vez.
func (s *Syncer) Start(ctx context.Context) {
	go s.lead(ctx)
}

func (s *Syncer) lead(ctx context.Context) {
	waiting := false // para avisar una sola vez que se queda en espera
	for {
		lock, ok, err := s.store.TryWorkerLock(ctx, workerLockName)
		switch {
		case err != nil && ctx.Err() == nil:
			slog.Warn("no se pudo tomar el lock de los workers", "error", err)
		case ok:
			waiting = false
			s.setRole("leader")
			slog.Info("esta instancia corre las sincronizaciones")
			s.runAsLeader(ctx, lock)
			lock.Release()
			if ctx.Err() != nil {
				return
			}
			slog.Warn("se perdió el lock de los workers; se reintenta")
		default:
			if ctx.Err() == nil && !waiting {
				slog.Info("otra instancia corre las sincronizaciones; esta queda en espera")
				waiting = true
			}
		}
		s.setRole("standby")
		select {
		case <-ctx.Done():
			return
		case <-time.After(lockRetry):
		}
	}
}

func (s *Syncer) setRole(role string) {
	s.mu.Lock()
	s.status.WorkerRole = role
	s.mu.Unlock()
}

// runAsLeader corre los workers hasta que se cierra el servidor o se pierde el lock.
func (s *Syncer) runAsLeader(ctx context.Context, lock *storage.WorkerLock) {
	workCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	s.runWorkers(workCtx, &wg)
	check := time.NewTicker(lockRetry)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			cancel()
			wg.Wait()
			return
		case <-check.C:
			checkCtx, checkCancel := context.WithTimeout(ctx, 10*time.Second)
			err := lock.Check(checkCtx)
			checkCancel()
			if err != nil && ctx.Err() == nil {
				slog.Error("el lock de los workers no responde", "error", err)
				cancel()
				wg.Wait()
				return
			}
		}
	}
}

func (s *Syncer) runWorkers(ctx context.Context, wg *sync.WaitGroup) {
	if removed, err := s.store.RemoveFallbackDuplicates(ctx); err != nil {
		s.event(ctx, "error", "duplicate_cleanup_failed", "No se pudieron depurar activos duplicados")
	} else if removed > 0 {
		s.event(ctx, "info", "duplicate_cleanup", fmt.Sprintf("Se depuraron %d activos duplicados del respaldo Binance", removed))
	}

	marketTicker := time.NewTicker(s.cfg.MarketRefresh)
	fxTicker := time.NewTicker(24 * time.Hour)
	cleanupTicker := time.NewTicker(24 * time.Hour)
	compactTicker := time.NewTicker(time.Hour)
	indicatorTicker := time.NewTicker(time.Hour)
	// El BCP publica una vez por día hábil; se consulta cada 6 h para tomarlo temprano.
	bcpTicker := time.NewTicker(6 * time.Hour)
	exchangeTicker := time.NewTicker(s.cfg.ExchangeRefresh)
	wg.Add(3)
	if s.alerts != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Bot de Telegram: vincula chats con /start y /stop (long polling).
			s.alerts.RunTelegram(ctx)
		}()
	}
	go func() {
		defer wg.Done()
		// Historial largo en su propia goroutine, con pausas entre llamadas.
		s.runBackfill(ctx)
	}()
	go func() {
		defer wg.Done()
		// Guaraní en su propia goroutine: no espera a CoinGecko ni lo demora.
		defer bcpTicker.Stop()
		defer exchangeTicker.Stop()
		s.syncBCP(ctx)
		s.syncExchanges(ctx)
		s.evaluateAlerts(ctx, storage.AlertCurrency)
		for {
			select {
			case <-ctx.Done():
				return
			case <-bcpTicker.C:
				s.syncBCP(ctx)
				s.evaluateAlerts(ctx, storage.AlertCurrency)
			case <-exchangeTicker.C:
				s.syncExchanges(ctx)
				s.evaluateAlerts(ctx, storage.AlertCurrency)
			}
		}
	}()
	go func() {
		defer wg.Done()
		defer indicatorTicker.Stop()
		defer marketTicker.Stop()
		defer fxTicker.Stop()
		defer cleanupTicker.Stop()
		defer compactTicker.Stop()
		// La primera sincronización corre en segundo plano para que el servidor
		// HTTP (y el health check) respondan de inmediato al arrancar.
		s.syncFX(ctx)
		s.syncFearGreed(ctx)
		s.syncMarkets(ctx)
		s.evaluateAlerts(ctx, storage.AlertAsset)
		s.cleanup(ctx)
		s.compact(ctx, true)
		for {
			select {
			case <-ctx.Done():
				return
			case <-marketTicker.C:
				s.syncMarkets(ctx)
				s.evaluateAlerts(ctx, storage.AlertAsset)
			case <-fxTicker.C:
				s.syncFX(ctx)
			case <-indicatorTicker.C:
				s.syncFearGreed(ctx)
			case <-cleanupTicker.C:
				s.cleanup(ctx)
			case <-compactTicker.C:
				s.compact(ctx, false)
			}
		}
	}()
}

// compact deja el historial escalonado: minuto 24 h, hora 90 días, día después.
func (s *Syncer) compact(ctx context.Context, full bool) {
	removed, err := s.store.CompactHistory(ctx, time.Now(), full)
	if err != nil {
		if ctx.Err() == nil {
			s.event(ctx, "error", "history_compact_failed", "No se pudo compactar el historial de precios")
		}
		return
	}
	if removed > 0 {
		slog.Info("historial compactado", "puntos_borrados", removed, "completo", full)
	}
}

func (s *Syncer) cleanup(ctx context.Context) {
	if s.cfg.HistoryRetention > 0 {
		if err := s.store.CleanupHistory(ctx, time.Now().Add(-s.cfg.HistoryRetention)); err != nil {
			s.event(ctx, "error", "history_cleanup_failed", "No se pudo limpiar el historial local")
		}
	}
	if err := s.store.CleanupExchangeQuotes(ctx, time.Now().AddDate(-1, 0, 0)); err != nil {
		s.event(ctx, "error", "exchange_cleanup_failed", "No se pudo limpiar el historial de casas de cambio")
	}
	if s.alerts != nil {
		s.alerts.CleanupEvents(ctx)
	}
	if removed, err := s.store.CleanupSessions(ctx, time.Now()); err != nil {
		s.event(ctx, "error", "session_cleanup_failed", "No se pudieron borrar las sesiones vencidas")
	} else if removed > 0 {
		slog.Info("sesiones vencidas borradas", "cantidad", removed)
	}
}

// event deja constancia en el log estructurado y en la tabla events (que ve
// el administrador en la web).
func (s *Syncer) event(ctx context.Context, level, eventType, message string) {
	slogLevel := slog.LevelInfo
	switch level {
	case "warning":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	}
	slog.Log(ctx, slogLevel, message, "event", eventType)
	if ctx.Err() != nil {
		return
	}
	if err := s.store.Log(ctx, level, eventType, message); err != nil {
		slog.Warn("no se pudo guardar el evento", "event", eventType, "error", err)
	}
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
			s.event(ctx, "warning", "rank_cleanup_failed", "No se pudieron depurar rankings viejos")
		}
	}
	if err != nil && total > 0 {
		// Algunas páginas se guardaron antes del error (típicamente HTTP 429):
		// se conserva lo obtenido en vez de mezclarlo con otra fuente.
		s.event(ctx, "warning", "coingecko_partial", fmt.Sprintf("CoinGecko interrumpido tras %d activos: %s", total, err.Error()))
		err = nil
		complete = false
	}
	if err != nil {
		// Fallback a Binance si CoinGecko falla por completo
		s.event(ctx, "warning", "coingecko_failed", fmt.Sprintf("CoinGecko falló: %s. Intentando Binance...", err.Error()))
		source = "Binance"
		total, complete, err = s.fetchBinanceMarkets(ctx, now)
	}
	if err != nil {
		s.mu.Lock()
		s.status.MarketError = err.Error()
		s.status.MarketAssets = total
		s.mu.Unlock()
		s.event(ctx, "error", "market_sync_failed", fmt.Sprintf("Sincronización cripto fallida (todas las APIs): %s", err.Error()))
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
	s.event(ctx, "info", "market_sync_completed", message)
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
		s.event(ctx, "error", "fx_sync_failed", err.Error())
		return
	}
	if err := s.store.SaveFX(ctx, response); err != nil {
		s.mu.Lock()
		s.status.FXError = "No se pudieron guardar los tipos de cambio"
		s.mu.Unlock()
		s.event(ctx, "error", "fx_storage_failed", "No se pudieron guardar los tipos de cambio")
		return
	}
	now := time.Now().UTC()
	s.mu.Lock()
	s.status.FXLastSuccess = &now
	s.status.FXError = ""
	s.mu.Unlock()
	s.event(ctx, "info", "fx_sync_completed", fmt.Sprintf("Tipos de cambio diarios actualizados para %d monedas", len(response)))
}

func (s *Syncer) syncFearGreed(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	value, err := s.fearGreed.Latest(ctx)
	if err != nil {
		s.event(ctx, "warning", "fear_greed_failed", err.Error())
		return
	}
	s.mu.Lock()
	s.status.FearGreed = &value
	s.mu.Unlock()
	updated := value.UpdatedAt
	if updated.IsZero() {
		updated = time.Now()
	}
	if err := s.store.SaveIndicator(ctx, storage.Indicator{
		Name: "fear_greed", Date: updated.UTC().Format("2006-01-02"), Value: float64(value.Value),
		Label: value.Classification, Source: value.Source, UpdatedAt: time.Now(),
	}); err != nil {
		s.event(ctx, "warning", "indicator_storage_failed", "No se pudo guardar el índice de miedo y codicia")
	}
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
		s.event(ctx, "error", "bcp_sync_failed", "Guaraní BCP: "+err.Error())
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
	s.event(ctx, "info", "bcp_sync_completed", message)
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
		s.event(ctx, "warning", "exchange_sync_failed", sourceNames[source]+": "+err.Error())
	}
}
