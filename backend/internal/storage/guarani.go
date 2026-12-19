package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Tablas de divisas con los mismos nombres y columnas que el esquema de
// Postgres de docs/PLAN.md, para que la migración de la fase 3 sea directa.
//
//   - fx_rates: tipos de cambio oficiales o de referencia por proveedor
//     (BCP vía Frankfurter v2, BCE vía Frankfurter v1). Una fila por día.
//   - exchange_quotes: pizarras de casas de cambio (DolarPy, Volpe, CriptoYa).
//     Se inserta una fila solo cuando cambian compra o venta; si el dato se
//     repite, se actualizan quoted_at y seen_at de la última fila.
const guaraniSchema = `
CREATE TABLE IF NOT EXISTS fx_rates (
  provider TEXT NOT NULL,
  base TEXT NOT NULL,
  currency TEXT NOT NULL,
  rate REAL NOT NULL,
  rate_date TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (provider, base, currency, rate_date)
);
CREATE INDEX IF NOT EXISTS idx_fx_rates_currency ON fx_rates(provider, currency, rate_date);
CREATE TABLE IF NOT EXISTS exchange_quotes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  house TEXT NOT NULL,
  house_name TEXT NOT NULL,
  branch TEXT NOT NULL DEFAULT '',
  currency TEXT NOT NULL,
  buy REAL NOT NULL,
  sell REAL NOT NULL,
  quoted_at TEXT NOT NULL,
  seen_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_exchange_quotes_key ON exchange_quotes(source, house, branch, currency, id);
CREATE INDEX IF NOT EXISTS idx_exchange_quotes_seen ON exchange_quotes(currency, seen_at);
`

// Proveedores de fx_rates.
const (
	ProviderBCP = "BCP"
	ProviderECB = "ECB"
)

// ExchangeQuote es el precio de una casa de cambio (o sucursal) en guaraníes.
// Buy es lo que paga la casa por una unidad de la moneda; Sell, lo que cobra.
type ExchangeQuote struct {
	Source    string    `json:"source"`
	House     string    `json:"house"`
	HouseName string    `json:"house_name"`
	Branch    string    `json:"branch"`
	Currency  string    `json:"currency"`
	Buy       float64   `json:"buy"`
	Sell      float64   `json:"sell"`
	QuotedAt  time.Time `json:"quoted_at"`
	SeenAt    time.Time `json:"seen_at"`
}

// FXQuote es la última tasa de una moneda con la del día hábil anterior.
type FXQuote struct {
	FXRate
	PrevRate float64 `json:"prev_rate,omitempty"`
	PrevDate string  `json:"prev_date,omitempty"`
}

type FXPoint struct {
	Date string  `json:"date"`
	Rate float64 `json:"rate"`
}

// migrateGuarani crea las tablas de divisas. Bases anteriores tenían fx_rates
// sin columna provider (solo BCE): se conservan sus filas con provider = 'ECB'.
func migrateGuarani(db *sql.DB) error {
	hasTable, hasProvider := false, false
	rows, err := db.Query(`PRAGMA table_info(fx_rates)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid, notNull, pk int
		var name, kind string
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &kind, &notNull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		hasTable = true
		if name == "provider" {
			hasProvider = true
		}
	}
	rows.Close()
	if hasTable && !hasProvider {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`ALTER TABLE fx_rates RENAME TO fx_rates_v1`); err != nil {
			return err
		}
		if _, err := tx.Exec(guaraniSchema); err != nil {
			return err
		}
		if _, err := tx.Exec(`
INSERT OR IGNORE INTO fx_rates(provider, base, currency, rate, rate_date, updated_at)
SELECT 'ECB', base, currency, rate, rate_date, updated_at FROM fx_rates_v1`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DROP TABLE fx_rates_v1`); err != nil {
			return err
		}
		return tx.Commit()
	}
	_, err = db.Exec(guaraniSchema)
	return err
}

func (s *Store) SaveFX(ctx context.Context, rates []FXRate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, rate := range rates {
		provider := rate.Provider
		if provider == "" {
			provider = ProviderECB
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO fx_rates(provider, base, currency, rate, rate_date, updated_at) VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(provider, base, currency, rate_date) DO UPDATE SET rate=excluded.rate, updated_at=excluded.updated_at`,
			provider, rate.Base, rate.Currency, rate.Rate, rate.RateDate,
			rate.UpdatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FX devuelve la última tasa de cada moneda de un proveedor.
func (s *Store) FX(ctx context.Context, provider string) ([]FXRate, error) {
	quotes, err := s.FXQuotes(ctx, provider)
	if err != nil {
		return nil, err
	}
	rates := make([]FXRate, len(quotes))
	for i, quote := range quotes {
		rates[i] = quote.FXRate
	}
	return rates, nil
}

// FXQuotes devuelve la última tasa de cada moneda de un proveedor junto con la
// anterior publicada, para mostrar la variación diaria.
func (s *Store) FXQuotes(ctx context.Context, provider string) ([]FXQuote, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT f.provider, f.base, f.currency, f.rate, f.rate_date, f.updated_at,
  COALESCE((SELECT p.rate FROM fx_rates AS p
    WHERE p.provider = f.provider AND p.base = f.base AND p.currency = f.currency AND p.rate_date < f.rate_date
    ORDER BY p.rate_date DESC LIMIT 1), 0),
  COALESCE((SELECT p.rate_date FROM fx_rates AS p
    WHERE p.provider = f.provider AND p.base = f.base AND p.currency = f.currency AND p.rate_date < f.rate_date
    ORDER BY p.rate_date DESC LIMIT 1), '')
FROM fx_rates AS f
WHERE f.provider = ? AND f.rate_date = (
  SELECT MAX(latest.rate_date) FROM fx_rates AS latest
  WHERE latest.provider = f.provider AND latest.base = f.base AND latest.currency = f.currency
)
ORDER BY f.base, f.currency`, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	quotes := make([]FXQuote, 0)
	for rows.Next() {
		var quote FXQuote
		var updatedAt string
		if err := rows.Scan(&quote.Provider, &quote.Base, &quote.Currency, &quote.Rate, &quote.RateDate,
			&updatedAt, &quote.PrevRate, &quote.PrevDate); err != nil {
			return nil, err
		}
		quote.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		quotes = append(quotes, quote)
	}
	return quotes, rows.Err()
}

// FXHistory devuelve la serie diaria de una moneda desde una fecha (YYYY-MM-DD).
func (s *Store) FXHistory(ctx context.Context, provider, currency, since string) ([]FXPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT rate_date, rate FROM fx_rates
WHERE provider = ? AND base = ? AND rate_date >= ? ORDER BY rate_date`,
		provider, strings.ToUpper(currency), since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]FXPoint, 0)
	for rows.Next() {
		var point FXPoint
		if err := rows.Scan(&point.Date, &point.Rate); err != nil {
			return nil, err
		}
		points = append(points, point)
	}
	return points, rows.Err()
}

// FXDays cuenta cuántas fechas hay guardadas de una moneda (para decidir si
// hace falta cargar el histórico).
func (s *Store) FXDays(ctx context.Context, provider, base string) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM fx_rates WHERE provider = ? AND base = ?`, provider, base).Scan(&count)
	return count, err
}

// SaveExchangeQuotes guarda una tanda de cotizaciones de una fuente. Si el
// último dato de esa casa, sucursal y moneda tiene la misma compra y venta,
// solo actualiza sus horas; si cambió, agrega una fila (historial de precios).
func (s *Store) SaveExchangeQuotes(ctx context.Context, quotes []ExchangeQuote, seenAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	seen := seenAt.UTC().Format(time.RFC3339Nano)
	for _, quote := range quotes {
		quoted := quote.QuotedAt
		if quoted.IsZero() {
			quoted = seenAt
		}
		quotedText := quoted.UTC().Format(time.RFC3339Nano)
		var id int64
		var buy, sell float64
		err := tx.QueryRowContext(ctx, `
SELECT id, buy, sell FROM exchange_quotes
WHERE source = ? AND house = ? AND branch = ? AND currency = ?
ORDER BY id DESC LIMIT 1`, quote.Source, quote.House, quote.Branch, quote.Currency).Scan(&id, &buy, &sell)
		switch {
		case err == nil && buy == quote.Buy && sell == quote.Sell:
			_, err = tx.ExecContext(ctx,
				`UPDATE exchange_quotes SET house_name = ?, quoted_at = ?, seen_at = ? WHERE id = ?`,
				quote.HouseName, quotedText, seen, id)
		case err == nil || errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `
INSERT INTO exchange_quotes(source, house, house_name, branch, currency, buy, sell, quoted_at, seen_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				quote.Source, quote.House, quote.HouseName, quote.Branch, quote.Currency,
				quote.Buy, quote.Sell, quotedText, seen)
		}
		if err != nil {
			return fmt.Errorf("guardar cotización %s/%s: %w", quote.Source, quote.House, err)
		}
	}
	return tx.Commit()
}

// LatestExchangeQuotes devuelve el último dato de cada casa y sucursal para una
// moneda, tomando solo lo visto en la última lectura exitosa de cada fuente
// (así una sucursal que dejó de publicarse no queda para siempre).
func (s *Store) LatestExchangeQuotes(ctx context.Context, currency string) ([]ExchangeQuote, error) {
	rows, err := s.db.QueryContext(ctx, `
WITH latest AS (
  SELECT MAX(id) AS id FROM exchange_quotes WHERE currency = ?
  GROUP BY source, house, branch
), last_seen AS (
  SELECT source, MAX(seen_at) AS seen_at FROM exchange_quotes WHERE currency = ? GROUP BY source
)
SELECT q.source, q.house, q.house_name, q.branch, q.currency, q.buy, q.sell, q.quoted_at, q.seen_at
FROM exchange_quotes AS q
JOIN latest ON latest.id = q.id
JOIN last_seen ON last_seen.source = q.source
WHERE q.seen_at >= strftime('%Y-%m-%dT%H:%M:%fZ', last_seen.seen_at, '-1 hour')
   OR q.seen_at = last_seen.seen_at
ORDER BY q.source, q.house, q.branch`, strings.ToUpper(currency), strings.ToUpper(currency))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	quotes := make([]ExchangeQuote, 0)
	for rows.Next() {
		var quote ExchangeQuote
		var quotedAt, seenAt string
		if err := rows.Scan(&quote.Source, &quote.House, &quote.HouseName, &quote.Branch, &quote.Currency,
			&quote.Buy, &quote.Sell, &quotedAt, &seenAt); err != nil {
			return nil, err
		}
		quote.QuotedAt, _ = time.Parse(time.RFC3339Nano, quotedAt)
		quote.SeenAt, _ = time.Parse(time.RFC3339Nano, seenAt)
		quotes = append(quotes, quote)
	}
	return quotes, rows.Err()
}

// CleanupExchangeQuotes borra cotizaciones de casas que no se ven desde antes
// de la fecha dada (retención de un año según docs/PLAN.md).
func (s *Store) CleanupExchangeQuotes(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM exchange_quotes WHERE seen_at < ?`,
		before.UTC().Format(time.RFC3339Nano))
	return err
}
