package market

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"agente-hadoken/backend/internal/storage"
)

const (
	// backfillRetryAfter es cuánto se espera para reintentar un activo fallido.
	backfillRetryAfter = time.Hour
	// backfillRefreshAfter es cada cuánto se vuelve a pedir el historial de un
	// activo ya cargado, para rellenar los huecos de cuando el servidor estuvo
	// apagado (el plan gratis de Render lo duerme sin visitas).
	backfillRefreshAfter = 7 * 24 * time.Hour
	// coinGeckoPause es cuánto se deja descansar a CoinGecko tras un HTTP 429.
	coinGeckoPause = 5 * time.Minute
	// binanceMaxDiff es la diferencia máxima aceptada entre el último cierre de
	// Binance y el precio actual: más que eso es otra moneda con el mismo ticker.
	binanceMaxDiff = 0.15
)

// HistoryStatus es el estado de la carga del historial largo.
type HistoryStatus struct {
	Plan       string     `json:"plan"`
	LastAsset  string     `json:"last_asset,omitempty"`
	LastSource string     `json:"last_source,omitempty"`
	LastRun    *time.Time `json:"last_run,omitempty"`
	LastError  string     `json:"last_error,omitempty"`
}

// runBackfill carga, de a un activo y con pausas, el historial largo.
func (s *Syncer) runBackfill(ctx context.Context) {
	for {
		s.backfillOne(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.cfg.HistoryBackfillInterval):
		}
	}
}

func (s *Syncer) backfillOne(ctx context.Context) {
	now := time.Now().UTC()
	job, ok, err := s.store.NextBackfill(ctx, s.cfg.HistoryBackfillTop, now, backfillRetryAfter, backfillRefreshAfter)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("no se pudo elegir el próximo historial a cargar", "error", err)
		}
		return
	}
	if !ok {
		return
	}
	points, source, loadErr := s.loadLongHistory(ctx, job)
	if ctx.Err() != nil {
		return
	}
	saved := 0
	if loadErr == nil {
		saved, loadErr = s.store.SaveHistoryPoints(ctx, job.AssetID, points)
	}
	if loadErr == nil {
		if _, err := s.store.CompactAssetHistory(ctx, job.AssetID, time.Now()); err != nil {
			slog.Warn("no se pudo compactar el historial cargado", "asset", job.AssetID, "error", err)
		}
	}
	if err := s.store.FinishBackfill(ctx, job.AssetID, source, len(points), loadErr, time.Now()); err != nil {
		slog.Warn("no se pudo registrar la carga del historial", "asset", job.AssetID, "error", err)
	}
	s.mu.Lock()
	s.status.History.LastAsset = job.AssetID
	s.status.History.LastSource = source
	s.status.History.LastRun = &now
	s.status.History.LastError = ""
	if loadErr != nil {
		s.status.History.LastError = loadErr.Error()
	}
	s.mu.Unlock()
	if loadErr != nil {
		s.event(ctx, "warning", "history_backfill_failed", fmt.Sprintf("Historial de %s: %s", job.AssetID, loadErr.Error()))
		return
	}
	slog.Info("historial largo cargado", "asset", job.AssetID, "source", source, "points", len(points), "new", saved)
}

// loadLongHistory pide el último año de un activo: diario más allá de 90 días
// y por hora entre 90 días y 24 h (el último día lo cubre el historial propio
// por minuto). Primero CoinGecko; si limita o falla, Binance.
func (s *Syncer) loadLongHistory(ctx context.Context, job storage.BackfillJob) ([]storage.PricePoint, string, error) {
	var cgErr error
	if s.coinGeckoAvailable() {
		points, err := s.coinGeckoHistory(ctx, job.AssetID)
		if err == nil {
			return points, HistorySourceCoinGecko, nil
		}
		if errors.Is(err, ErrRateLimited) {
			s.pauseCoinGecko()
		}
		cgErr = err
	} else {
		cgErr = errors.New("CoinGecko en pausa por límite de llamadas")
	}
	points, err := s.binanceHistory(ctx, job)
	if err == nil {
		return points, HistorySourceBinance, nil
	}
	return nil, "", fmt.Errorf("%v; respaldo Binance: %v", cgErr, err)
}

func (s *Syncer) coinGeckoAvailable() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return time.Now().After(s.coinGeckoPausedUntil)
}

func (s *Syncer) pauseCoinGecko() {
	s.mu.Lock()
	s.coinGeckoPausedUntil = time.Now().Add(coinGeckoPause)
	s.mu.Unlock()
}

func (s *Syncer) coinGeckoHistory(ctx context.Context, id string) ([]storage.PricePoint, error) {
	daily, err := s.chart.Chart(ctx, id, HistoryDays)
	if err != nil {
		return nil, err
	}
	// Las dos llamadas se separan para no gastar de golpe el cupo por minuto,
	// que la API sin clave comparte con la sincronización del mercado.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(s.cfg.HistoryBackfillInterval / 2):
	}
	hourly, err := s.chart.Chart(ctx, id, hourlyDays)
	if err != nil {
		return nil, err
	}
	return mergeTiers(daily, hourly, time.Now()), nil
}

func (s *Syncer) binanceHistory(ctx context.Context, job storage.BackfillJob) ([]storage.PricePoint, error) {
	if job.Symbol == "" {
		return nil, errors.New("activo sin ticker")
	}
	daily, err := s.klines.Klines(ctx, job.Symbol, "1d", HistoryDays, time.Time{})
	if err != nil {
		return nil, err
	}
	if last := daily[len(daily)-1].Price; job.Price > 0 && math.Abs(last-job.Price)/job.Price > binanceMaxDiff {
		return nil, fmt.Errorf("el par %sUSDT no coincide con el precio actual", job.Symbol)
	}
	// 90 días por hora son 2160 velas: tres llamadas de hasta 1000, hacia atrás.
	hourly := []storage.PricePoint{}
	end := time.Time{}
	for len(hourly) < hourlyDays*24 {
		batch, err := s.klines.Klines(ctx, job.Symbol, "1h", 1000, end)
		if err != nil {
			return nil, err
		}
		hourly = append(batch, hourly...)
		if len(batch) < 1000 {
			break
		}
		end = batch[0].At.Add(-time.Hour - time.Millisecond)
	}
	return mergeTiers(daily, hourly, time.Now()), nil
}

// mergeTiers arma la serie escalonada: los diarios de más de 90 días y los
// horarios entre 90 días y 24 h.
func mergeTiers(daily, hourly []storage.PricePoint, now time.Time) []storage.PricePoint {
	hourCut := now.Add(-storage.MinuteTier)
	dayCut := now.Add(-storage.HourTier)
	out := make([]storage.PricePoint, 0, len(daily)+len(hourly))
	for _, point := range daily {
		if point.At.Before(dayCut) {
			out = append(out, point)
		}
	}
	for _, point := range hourly {
		if !point.At.Before(dayCut) && point.At.Before(hourCut) {
			out = append(out, point)
		}
	}
	return out
}
