package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Tablas de divisas (ver migrations/):
//
//   - fx_rates: tipos de cambio oficiales o de referencia por proveedor
//     (BCP vía Frankfurter v2, BCE vía Frankfurter v1). Una fila por día.
//   - exchange_quotes: pizarras de casas de cambio (DolarPy, Volpe, CriptoYa).
//     Se inserta una fila solo cuando cambian compra o venta; si el dato se
//     repite, se actualizan quoted_at y seen_at de la última fila.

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
		if _, err := tx.ExecContext(ctx, s.rb(`
INSERT INTO fx_rates(provider, base, currency, rate, rate_date, updated_at) VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(provider, base, currency, rate_date) DO UPDATE SET rate=excluded.rate, updated_at=excluded.updated_at`),
			provider, rate.Base, rate.Currency, rate.Rate, rate.RateDate, s.ts(rate.UpdatedAt)); err != nil {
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
	rows, err := s.db.QueryContext(ctx, s.rb(`
SELECT f.provider, f.base, f.currency, f.rate, f.rate_date, f.updated_at,
  COALESCE((SELECT p.rate FROM fx_rates AS p
    WHERE p.provider = f.provider AND p.base = f.base AND p.currency = f.currency AND p.rate_date < f.rate_date
    ORDER BY p.rate_date DESC LIMIT 1), 0),
  (SELECT p.rate_date FROM fx_rates AS p
    WHERE p.provider = f.provider AND p.base = f.base AND p.currency = f.currency AND p.rate_date < f.rate_date
    ORDER BY p.rate_date DESC LIMIT 1)
FROM fx_rates AS f
WHERE f.provider = ? AND f.rate_date = (
  SELECT MAX(latest.rate_date) FROM fx_rates AS latest
  WHERE latest.provider = f.provider AND latest.base = f.base AND latest.currency = f.currency
)
ORDER BY f.base, f.currency`), provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	quotes := make([]FXQuote, 0)
	for rows.Next() {
		var quote FXQuote
		var updatedAt dbTime
		var rateDate, prevDate dbDate
		if err := rows.Scan(&quote.Provider, &quote.Base, &quote.Currency, &quote.Rate, &rateDate,
			&updatedAt, &quote.PrevRate, &prevDate); err != nil {
			return nil, err
		}
		quote.RateDate, quote.PrevDate = string(rateDate), string(prevDate)
		quote.UpdatedAt = updatedAt.Time
		quotes = append(quotes, quote)
	}
	return quotes, rows.Err()
}

// FXHistory devuelve la serie diaria de una moneda desde una fecha (YYYY-MM-DD).
func (s *Store) FXHistory(ctx context.Context, provider, currency, since string) ([]FXPoint, error) {
	rows, err := s.db.QueryContext(ctx, s.rb(`
SELECT rate_date, rate FROM fx_rates
WHERE provider = ? AND base = ? AND rate_date >= ? ORDER BY rate_date`),
		provider, strings.ToUpper(currency), since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]FXPoint, 0)
	for rows.Next() {
		var point FXPoint
		var date dbDate
		if err := rows.Scan(&date, &point.Rate); err != nil {
			return nil, err
		}
		point.Date = string(date)
		points = append(points, point)
	}
	return points, rows.Err()
}

// FXDays cuenta cuántas fechas hay guardadas de una moneda (para decidir si
// hace falta cargar el histórico).
func (s *Store) FXDays(ctx context.Context, provider, base string) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		s.rb(`SELECT COUNT(*) FROM fx_rates WHERE provider = ? AND base = ?`), provider, base).Scan(&count)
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
	seen := s.ts(seenAt)
	for _, quote := range quotes {
		quoted := quote.QuotedAt
		if quoted.IsZero() {
			quoted = seenAt
		}
		quotedText := s.ts(quoted)
		var id int64
		var buy, sell float64
		err := tx.QueryRowContext(ctx, s.rb(`
SELECT id, buy, sell FROM exchange_quotes
WHERE source = ? AND house = ? AND branch = ? AND currency = ?
ORDER BY id DESC LIMIT 1`), quote.Source, quote.House, quote.Branch, quote.Currency).Scan(&id, &buy, &sell)
		switch {
		case err == nil && buy == quote.Buy && sell == quote.Sell:
			_, err = tx.ExecContext(ctx,
				s.rb(`UPDATE exchange_quotes SET house_name = ?, quoted_at = ?, seen_at = ? WHERE id = ?`),
				quote.HouseName, quotedText, seen, id)
		case err == nil || errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, s.rb(`
INSERT INTO exchange_quotes(source, house, house_name, branch, currency, buy, sell, quoted_at, seen_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`),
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
	// Una sucursal cuenta si se vio hasta una hora antes de la última lectura de su fuente.
	window := `q.seen_at >= strftime('%Y-%m-%dT%H:%M:%fZ', last_seen.seen_at, '-1 hour')`
	if s.dialect == Postgres {
		window = `q.seen_at >= last_seen.seen_at - interval '1 hour'`
	}
	rows, err := s.db.QueryContext(ctx, s.rb(`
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
WHERE `+window+`
   OR q.seen_at = last_seen.seen_at
ORDER BY q.source, q.house, q.branch`), strings.ToUpper(currency), strings.ToUpper(currency))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	quotes := make([]ExchangeQuote, 0)
	for rows.Next() {
		var quote ExchangeQuote
		var quotedAt, seenAt dbTime
		if err := rows.Scan(&quote.Source, &quote.House, &quote.HouseName, &quote.Branch, &quote.Currency,
			&quote.Buy, &quote.Sell, &quotedAt, &seenAt); err != nil {
			return nil, err
		}
		quote.QuotedAt = quotedAt.Time
		quote.SeenAt = seenAt.Time
		quotes = append(quotes, quote)
	}
	return quotes, rows.Err()
}

// CleanupExchangeQuotes borra cotizaciones de casas que no se ven desde antes
// de la fecha dada (retención de un año según docs/PLAN.md).
func (s *Store) CleanupExchangeQuotes(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM exchange_quotes WHERE seen_at < ?`), s.ts(before))
	return err
}
