package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type Asset struct {
	ID            string    `json:"id"`
	Symbol        string    `json:"symbol"`
	Name          string    `json:"name"`
	Image         string    `json:"image"`
	Rank          int       `json:"rank"`
	Price         float64   `json:"price"`
	MarketCap     float64   `json:"market_cap"`
	Volume24h     float64   `json:"volume_24h"`
	High24h       float64   `json:"high_24h"`
	Low24h        float64   `json:"low_24h"`
	Change1h      float64   `json:"change_1h"`
	Change24h     float64   `json:"change_24h"`
	Change7d      float64   `json:"change_7d"`
	LastUpdated   time.Time `json:"last_updated"`
	RecordedAt    time.Time `json:"recorded_at"`
	SparklineIn7d []float64 `json:"sparkline_7d"`
}

type FXRate struct {
	Provider  string    `json:"provider"`
	Base      string    `json:"base"`
	Currency  string    `json:"currency"`
	Rate      float64   `json:"rate"`
	RateDate  string    `json:"rate_date"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Event struct {
	ID        int64     `json:"id"`
	Level     string    `json:"level"`
	Type      string    `json:"type"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

type Summary struct {
	Assets       int       `json:"assets"`
	MarketCap    float64   `json:"market_cap"`
	Volume24h    float64   `json:"volume_24h"`
	BTCDominance float64   `json:"btc_dominance"`
	ETHDominance float64   `json:"eth_dominance"`
	UpdatedAt    time.Time `json:"updated_at"`
}

const upsertPriceHistory = `INSERT INTO price_history(asset_id, recorded_at, price) VALUES(?, ?, ?)
ON CONFLICT(asset_id, recorded_at) DO UPDATE SET price = excluded.price`

// AssetQuery describe una consulta paginada del listado de activos.
// Sort admite "" (ranking), "gainers" y "losers" (top 100 por capitalización) y "volume".
type AssetQuery struct {
	Search        string
	Page          int
	PageSize      int
	Sort          string
	UserKey       string
	OnlyFavorites bool
}

type PricePoint struct {
	At    time.Time `json:"at"`
	Price float64   `json:"price"`
}

func (s *Store) Log(ctx context.Context, level, eventType, message string) error {
	_, err := s.db.ExecContext(ctx,
		s.rb(`INSERT INTO events(level, event_type, message, created_at) VALUES(?, ?, ?, ?)`),
		level, eventType, message, s.ts(time.Now()))
	return err
}

func (s *Store) SaveAssets(ctx context.Context, assets []Asset, recordedAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, asset := range assets {
		sparkline, err := json.Marshal(asset.SparklineIn7d)
		if err != nil {
			return fmt.Errorf("serializar sparkline para %s: %w", asset.ID, err)
		}
		if asset.LastUpdated.IsZero() {
			asset.LastUpdated = recordedAt
		}
		_, err = tx.ExecContext(ctx, s.rb(`
INSERT INTO assets (
 id, symbol, name, image, rank, price, market_cap, volume_24h, high_24h,
 low_24h, change_1h, change_24h, change_7d, last_updated, recorded_at, sparkline_7d
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
 symbol=excluded.symbol, name=excluded.name, image=excluded.image,
 rank=excluded.rank, price=excluded.price, market_cap=excluded.market_cap,
 volume_24h=excluded.volume_24h, high_24h=excluded.high_24h, low_24h=excluded.low_24h,
 change_1h=excluded.change_1h, change_24h=excluded.change_24h,
 change_7d=excluded.change_7d, last_updated=excluded.last_updated,
 recorded_at=excluded.recorded_at, sparkline_7d=excluded.sparkline_7d`),
			asset.ID, asset.Symbol, asset.Name, asset.Image, asset.Rank, asset.Price,
			asset.MarketCap, asset.Volume24h, asset.High24h, asset.Low24h,
			asset.Change1h, asset.Change24h, asset.Change7d,
			s.ts(asset.LastUpdated), s.ts(recordedAt), string(sparkline))
		if err != nil {
			return fmt.Errorf("guardar activo %s: %w", asset.ID, err)
		}
		_, err = tx.ExecContext(ctx, s.rb(upsertPriceHistory), asset.ID, s.ts(recordedAt), asset.Price)
		if err != nil {
			return fmt.Errorf("guardar historial de %s: %w", asset.ID, err)
		}
	}
	return tx.Commit()
}

// MergeFallbackAssets integra cotizaciones de una fuente de respaldo (Binance)
// que identifica activos por ticker. Si ya existe un activo con ese símbolo
// (cargado desde CoinGecko), actualiza solo sus campos de precio y conserva
// nombre, logo, ranking y capitalización; así no se crean duplicados como
// "btc" junto a "bitcoin". Los símbolos desconocidos se insertan sin ranking.
func (s *Store) MergeFallbackAssets(ctx context.Context, assets []Asset, recordedAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	recorded := s.ts(recordedAt)
	newAssets := make([]Asset, 0)
	for _, asset := range assets {
		var existingID string
		err := tx.QueryRowContext(ctx, s.rb(`
SELECT id FROM assets WHERE symbol = ? AND id <> ?
ORDER BY CASE WHEN rank = 0 THEN 1 ELSE 0 END, rank, market_cap DESC LIMIT 1`),
			asset.Symbol, asset.ID).Scan(&existingID)
		if errors.Is(err, sql.ErrNoRows) {
			newAssets = append(newAssets, asset)
			continue
		}
		if err != nil {
			return fmt.Errorf("buscar activo %s: %w", asset.Symbol, err)
		}
		lastUpdated := asset.LastUpdated
		if lastUpdated.IsZero() {
			lastUpdated = recordedAt
		}
		if _, err := tx.ExecContext(ctx, s.rb(`
UPDATE assets SET price = ?, high_24h = ?, low_24h = ?, change_24h = ?,
 last_updated = ?, recorded_at = ? WHERE id = ?`),
			asset.Price, asset.High24h, asset.Low24h, asset.Change24h,
			s.ts(lastUpdated), recorded, existingID); err != nil {
			return fmt.Errorf("actualizar activo %s: %w", existingID, err)
		}
		if _, err := tx.ExecContext(ctx, s.rb(upsertPriceHistory), existingID, recorded, asset.Price); err != nil {
			return fmt.Errorf("guardar historial de %s: %w", existingID, err)
		}
		// Si quedó una fila "huérfana" del respaldo con el mismo ticker, se elimina.
		if _, err := tx.ExecContext(ctx, s.rb(`DELETE FROM assets WHERE id = ? AND image = '' AND market_cap = 0`), asset.ID); err != nil {
			return fmt.Errorf("depurar duplicado %s: %w", asset.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(newAssets) == 0 {
		return nil
	}
	return s.SaveAssets(ctx, newAssets, recordedAt)
}

// RemoveFallbackDuplicates borra filas creadas por el respaldo Binance (sin logo
// ni capitalización, con id igual al ticker) cuando ya existe el mismo símbolo
// con datos completos. Corrige bases creadas por versiones anteriores.
func (s *Store) RemoveFallbackDuplicates(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `
DELETE FROM assets
WHERE image = '' AND market_cap = 0 AND id = lower(symbol)
  AND EXISTS (
    SELECT 1 FROM assets AS complete
    WHERE complete.symbol = assets.symbol AND complete.id <> assets.id AND complete.image <> ''
  )`)
	if err != nil {
		return 0, err
	}
	// Versiones anteriores guardaban el puesto de Binance como ranking: esas
	// filas sin capitalización aparecían mezcladas con el top (p. ej. QTUM #7).
	if _, err := s.db.ExecContext(ctx,
		`UPDATE assets SET rank = 0 WHERE image = '' AND market_cap = 0 AND rank > 0`); err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ClearStaleRanks quita el ranking a los activos que no vinieron en la última
// sincronización completa de CoinGecko, para que no compartan puesto con los vigentes.
func (s *Store) ClearStaleRanks(ctx context.Context, recordedAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		s.rb(`UPDATE assets SET rank = 0 WHERE rank > 0 AND recorded_at <> ?`), s.ts(recordedAt))
	return err
}

func (s *Store) Assets(ctx context.Context, q AssetQuery) ([]Asset, int, error) {
	pageSize := q.PageSize
	like := s.like()
	join, where := "", "WHERE (? = '' OR name "+like+" ? OR symbol "+like+" ?)"
	pattern := "%" + q.Search + "%"
	args := []any{q.Search, pattern, pattern}
	if q.OnlyFavorites {
		join = "JOIN favorites AS fav ON fav.asset_id = assets.id AND fav.user_key = ?"
		args = append([]any{q.UserKey}, args...)
	}
	order := "CASE WHEN rank = 0 THEN 1 ELSE 0 END, rank, market_cap DESC, volume_24h DESC"
	switch q.Sort {
	case "gainers":
		// Solo el top 100: así las subas no las dominan activos mínimos sin liquidez.
		where += " AND market_cap > 0 AND rank BETWEEN 1 AND 100"
		order = "change_24h DESC, market_cap DESC"
	case "losers":
		where += " AND market_cap > 0 AND rank BETWEEN 1 AND 100"
		order = "change_24h ASC, market_cap DESC"
	case "volume":
		order = "volume_24h DESC, market_cap DESC"
	}
	var total int
	if err := s.db.QueryRowContext(ctx,
		s.rb("SELECT COUNT(*) FROM assets "+join+" "+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.rb(assetColumns+`
FROM assets `+join+" "+where+`
ORDER BY `+order+`
LIMIT ? OFFSET ?`), append(args, pageSize, (q.Page-1)*pageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	assets := make([]Asset, 0, pageSize)
	for rows.Next() {
		asset, err := scanAsset(rows)
		if err != nil {
			return nil, 0, err
		}
		assets = append(assets, asset)
	}
	return assets, total, rows.Err()
}

const assetColumns = `
SELECT id, symbol, name, image, rank, price, market_cap, volume_24h, high_24h,
 low_24h, change_1h, change_24h, change_7d, last_updated, recorded_at, sparkline_7d`

// scanAsset lee una fila con las columnas de assetColumns.
func scanAsset(row interface{ Scan(...any) error }) (Asset, error) {
	var asset Asset
	var lastUpdated, recordedAt dbTime
	var sparkline []byte
	if err := row.Scan(
		&asset.ID, &asset.Symbol, &asset.Name, &asset.Image, &asset.Rank, &asset.Price,
		&asset.MarketCap, &asset.Volume24h, &asset.High24h, &asset.Low24h,
		&asset.Change1h, &asset.Change24h, &asset.Change7d, &lastUpdated,
		&recordedAt, &sparkline); err != nil {
		return Asset{}, err
	}
	asset.LastUpdated = lastUpdated.Time
	asset.RecordedAt = recordedAt.Time
	if err := json.Unmarshal(sparkline, &asset.SparklineIn7d); err != nil {
		return Asset{}, fmt.Errorf("leer sparkline %s: %w", asset.ID, err)
	}
	return asset, nil
}

// AssetByID devuelve un activo por su identificador (el de CoinGecko, p. ej.
// "bitcoin"), para la ficha de cada moneda. ErrNotFound si no existe.
func (s *Store) AssetByID(ctx context.Context, id string) (Asset, error) {
	asset, err := scanAsset(s.db.QueryRowContext(ctx, s.rb(assetColumns+` FROM assets WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, ErrNotFound
	}
	return asset, err
}

func (s *Store) Summary(ctx context.Context) (Summary, error) {
	var summary Summary
	var updatedAt dbTime
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*), COALESCE(SUM(market_cap), 0), COALESCE(SUM(volume_24h), 0), MAX(recorded_at)
FROM assets`).Scan(&summary.Assets, &summary.MarketCap, &summary.Volume24h, &updatedAt)
	if err != nil {
		return Summary{}, err
	}
	summary.UpdatedAt = updatedAt.Time
	if summary.MarketCap > 0 {
		var btc, eth float64
		if err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(CASE WHEN id = 'bitcoin' THEN market_cap END), 0),
       COALESCE(SUM(CASE WHEN id = 'ethereum' THEN market_cap END), 0)
FROM assets`).Scan(&btc, &eth); err != nil {
			return Summary{}, err
		}
		summary.BTCDominance = btc / summary.MarketCap * 100
		summary.ETHDominance = eth / summary.MarketCap * 100
	}
	return summary, nil
}

func (s *Store) History(ctx context.Context, assetID string, since time.Time) ([]PricePoint, error) {
	rows, err := s.db.QueryContext(ctx, s.rb(`
SELECT recorded_at, price FROM price_history
WHERE asset_id = ? AND recorded_at >= ? ORDER BY recorded_at`),
		assetID, s.ts(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]PricePoint, 0)
	for rows.Next() {
		var recordedAt dbTime
		var point PricePoint
		if err := rows.Scan(&recordedAt, &point.Price); err != nil {
			return nil, err
		}
		point.At = recordedAt.Time
		points = append(points, point)
	}
	return points, rows.Err()
}

func (s *Store) Events(ctx context.Context, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, s.rb(`
SELECT id, level, event_type, message, created_at FROM events ORDER BY id DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]Event, 0, limit)
	for rows.Next() {
		var event Event
		var createdAt dbTime
		if err := rows.Scan(&event.ID, &event.Level, &event.Type, &event.Message, &createdAt); err != nil {
			return nil, err
		}
		event.CreatedAt = createdAt.Time
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *Store) CleanupHistory(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM price_history WHERE recorded_at < ?`), s.ts(before))
	return err
}
