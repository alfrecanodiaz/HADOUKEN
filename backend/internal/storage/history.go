package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Escalones del historial propio (docs/PLAN.md § 3): un punto por minuto las
// últimas 24 h, uno por hora hasta 90 días y uno por día después.
const (
	MinuteTier = 24 * time.Hour
	HourTier   = 90 * 24 * time.Hour
)

// compactLookback es cuánto hacia atrás revisa cada compactación periódica;
// la primera del arranque recorre toda la tabla.
const compactLookback = 3 * 24 * time.Hour

// Estados de la carga inicial de un activo.
const (
	BackfillRequested = "requested"
	BackfillDone      = "done"
	BackfillFailed    = "failed"
)

// BackfillMaxAttempts es cuántas veces se intenta un activo antes de darlo por
// no disponible en las fuentes gratis.
const BackfillMaxAttempts = 3

// BackfillJob es el próximo activo a cargar.
type BackfillJob struct {
	AssetID string
	Symbol  string
	// Price es el precio actual, para descartar un par de Binance de otra moneda
	// con el mismo ticker.
	Price float64
}

// SaveHistoryPoints guarda puntos de una fuente externa sin pisar los propios:
// si ya hay un punto en esa misma hora exacta, gana el que estaba.
func (s *Store) SaveHistoryPoints(ctx context.Context, assetID string, points []PricePoint) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, s.rb(`INSERT INTO price_history(asset_id, recorded_at, price) VALUES(?, ?, ?)
ON CONFLICT(asset_id, recorded_at) DO NOTHING`))
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	saved := 0
	for _, point := range points {
		if point.Price <= 0 || point.At.IsZero() {
			continue
		}
		result, err := stmt.ExecContext(ctx, assetID, s.ts(point.At), point.Price)
		if err != nil {
			return 0, fmt.Errorf("guardar punto de %s: %w", assetID, err)
		}
		if n, _ := result.RowsAffected(); n > 0 {
			saved++
		}
	}
	return saved, tx.Commit()
}

// bucket devuelve la expresión SQL que agrupa recorded_at por hora o por día.
// SQLite guarda RFC 3339 en UTC: los primeros 13 caracteres son la hora.
func (s *Store) bucket(unit string) string {
	if s.dialect == Postgres {
		return "date_trunc('" + unit + "', recorded_at AT TIME ZONE 'UTC')"
	}
	if unit == "hour" {
		return "substr(recorded_at, 1, 13)"
	}
	return "substr(recorded_at, 1, 10)"
}

// compactRange deja un solo punto por activo y por hora (o día) entre from y
// to: el último, que es el cierre de ese tramo.
func (s *Store) compactRange(ctx context.Context, unit, assetID string, from, to time.Time) (int64, error) {
	if !from.Before(to) {
		return 0, nil
	}
	filter, args := "", []any{s.ts(from), s.ts(to)}
	if assetID != "" {
		filter, args = " AND asset_id = ?", append(args, assetID)
	}
	result, err := s.db.ExecContext(ctx, s.rb(`
DELETE FROM price_history WHERE (asset_id, recorded_at) IN (
  SELECT asset_id, recorded_at FROM (
    SELECT asset_id, recorded_at,
      ROW_NUMBER() OVER (PARTITION BY asset_id, `+s.bucket(unit)+` ORDER BY recorded_at DESC) AS rn
    FROM price_history WHERE recorded_at >= ? AND recorded_at < ?`+filter+`
  ) AS ranked WHERE rn > 1
)`), args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// CompactHistory aplica los escalones: pasadas las 24 h queda un punto por
// hora y pasados los 90 días uno por día. Con full recorre toda la tabla; si
// no, solo los últimos días de cada tramo, que es lo nuevo desde la vez anterior.
func (s *Store) CompactHistory(ctx context.Context, now time.Time, full bool) (int64, error) {
	return s.compact(ctx, "", now, full)
}

// CompactAssetHistory compacta toda la serie de un activo, después de sumarle
// puntos de una carga inicial.
func (s *Store) CompactAssetHistory(ctx context.Context, assetID string, now time.Time) (int64, error) {
	return s.compact(ctx, assetID, now, true)
}

func (s *Store) compact(ctx context.Context, assetID string, now time.Time, full bool) (int64, error) {
	now = now.UTC()
	hourTo := now.Add(-MinuteTier).Truncate(time.Hour)
	dayTo := now.Add(-HourTier).Truncate(24 * time.Hour)
	hourFrom, dayFrom := hourTo.Add(-compactLookback), dayTo.Add(-compactLookback)
	if full {
		hourFrom, dayFrom = dayTo, time.Unix(0, 0).UTC()
	}
	hours, err := s.compactRange(ctx, "hour", assetID, hourFrom, hourTo)
	if err != nil {
		return 0, fmt.Errorf("compactar por hora: %w", err)
	}
	days, err := s.compactRange(ctx, "day", assetID, dayFrom, dayTo)
	if err != nil {
		return hours, fmt.Errorf("compactar por día: %w", err)
	}
	return hours + days, nil
}

// RequestBackfill pide cargar el historial largo de un activo con prioridad
// (cuando alguien abre su ficha). No hace nada si ya está cargado o pedido.
func (s *Store) RequestBackfill(ctx context.Context, assetID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO history_backfill(asset_id, status, updated_at)
SELECT id, ?, ? FROM assets WHERE id = ?
ON CONFLICT(asset_id) DO NOTHING`), BackfillRequested, s.ts(now), assetID)
	return err
}

// BackfillStatus devuelve el estado de la carga de un activo ("" si nunca se
// pidió) y la fuente de la última carga buena.
func (s *Store) BackfillStatus(ctx context.Context, assetID string) (string, string, error) {
	var status, source string
	var attempts int
	err := s.db.QueryRowContext(ctx, s.rb(`SELECT status, source, attempts FROM history_backfill WHERE asset_id = ?`), assetID).
		Scan(&status, &source, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if status == BackfillFailed && attempts < BackfillMaxAttempts {
		// Todavía se reintenta: para la ficha sigue en curso.
		status = BackfillRequested
	}
	return status, source, nil
}

// NextBackfill elige el próximo activo a cargar, en este orden: los pedidos
// desde una ficha, los primeros top del ranking que nunca se cargaron, los
// fallidos que se pueden reintentar y, por último, los cargados hace más de
// refreshAfter (para rellenar huecos de cuando el servidor estuvo apagado).
func (s *Store) NextBackfill(ctx context.Context, top int, now time.Time, retryAfter, refreshAfter time.Duration) (BackfillJob, bool, error) {
	queries := []struct {
		query string
		args  []any
	}{
		{`SELECT a.id, a.symbol, a.price FROM history_backfill b JOIN assets a ON a.id = b.asset_id
WHERE b.status = ? ORDER BY b.updated_at LIMIT 1`, []any{BackfillRequested}},
		{`SELECT id, symbol, price FROM assets WHERE rank BETWEEN 1 AND ?
AND NOT EXISTS (SELECT 1 FROM history_backfill b WHERE b.asset_id = assets.id)
ORDER BY rank LIMIT 1`, []any{top}},
		{`SELECT a.id, a.symbol, a.price FROM history_backfill b JOIN assets a ON a.id = b.asset_id
WHERE b.status = ? AND b.attempts < ? AND b.updated_at < ? ORDER BY b.updated_at LIMIT 1`,
			[]any{BackfillFailed, BackfillMaxAttempts, s.ts(now.Add(-retryAfter))}},
		{`SELECT a.id, a.symbol, a.price FROM history_backfill b JOIN assets a ON a.id = b.asset_id
WHERE b.status = ? AND b.updated_at < ? AND a.rank BETWEEN 1 AND ? ORDER BY b.updated_at LIMIT 1`,
			[]any{BackfillDone, s.ts(now.Add(-refreshAfter)), max(top, 1)}},
	}
	for _, q := range queries {
		var job BackfillJob
		err := s.db.QueryRowContext(ctx, s.rb(q.query), q.args...).Scan(&job.AssetID, &job.Symbol, &job.Price)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return BackfillJob{}, false, err
		}
		return job, true, nil
	}
	return BackfillJob{}, false, nil
}

// FinishBackfill registra el resultado de una carga. Con error suma un intento,
// salvo que el activo ya estuviera cargado (falló un relleno de huecos): ese
// sigue como cargado y se reintenta en el próximo relleno.
func (s *Store) FinishBackfill(ctx context.Context, assetID, source string, points int, loadErr error, now time.Time) error {
	if loadErr == nil {
		_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO history_backfill(asset_id, status, source, points, attempts, error, updated_at)
VALUES(?, ?, ?, ?, 0, '', ?)
ON CONFLICT(asset_id) DO UPDATE SET status = excluded.status, source = excluded.source,
 points = excluded.points, attempts = 0, error = '', updated_at = excluded.updated_at`),
			assetID, BackfillDone, source, points, s.ts(now))
		return err
	}
	message := loadErr.Error()
	if len(message) > 300 {
		message = message[:300]
	}
	_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO history_backfill(asset_id, status, attempts, error, updated_at)
VALUES(?, ?, 1, ?, ?)
ON CONFLICT(asset_id) DO UPDATE SET
 status = CASE WHEN history_backfill.status = 'done' THEN 'done' ELSE excluded.status END,
 attempts = CASE WHEN history_backfill.status = 'done' THEN 0 ELSE history_backfill.attempts + 1 END,
 error = excluded.error, updated_at = excluded.updated_at`),
		assetID, BackfillFailed, message, s.ts(now))
	return err
}
