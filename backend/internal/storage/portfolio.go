package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Lados de una operación de la cartera.
const (
	SideBuy  = "buy"
	SideSell = "sell"
)

// Monedas del precio de una operación.
const (
	CurrencyUSD = "USD"
	CurrencyPYG = "PYG"
)

// MaxPortfolioTx es el máximo de operaciones por usuario: alcanza de sobra para
// una cartera personal y evita que una cuenta llene la base.
const MaxPortfolioTx = 2000

// ErrTooManyTx se devuelve al superar MaxPortfolioTx.
var ErrTooManyTx = errors.New("demasiadas operaciones")

// PortfolioTx es una compra o venta registrada por el usuario. El precio va en
// la moneda indicada (USD o PYG) por unidad del activo.
type PortfolioTx struct {
	ID         int64     `json:"id"`
	AssetID    string    `json:"asset_id"`
	Side       string    `json:"side"`
	Quantity   float64   `json:"quantity"`
	Price      float64   `json:"price"`
	Currency   string    `json:"currency"`
	ExecutedAt time.Time `json:"executed_at"`
	Note       string    `json:"note"`
	CreatedAt  time.Time `json:"created_at"`
}

// AddPortfolioTx guarda una operación. Devuelve ErrNotFound si el activo no
// existe y ErrTooManyTx si el usuario llegó al máximo. La coherencia de la
// cartera (no vender más de lo que se tiene) la valida quien llama.
func (s *Store) AddPortfolioTx(ctx context.Context, userKey string, tx PortfolioTx) (PortfolioTx, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx, s.rb(`SELECT COUNT(*) FROM assets WHERE id = ?`), tx.AssetID).Scan(&exists); err != nil {
		return PortfolioTx{}, err
	}
	if exists == 0 {
		return PortfolioTx{}, ErrNotFound
	}
	var count int
	if err := s.db.QueryRowContext(ctx, s.rb(`SELECT COUNT(*) FROM portfolio_tx WHERE user_key = ?`), userKey).Scan(&count); err != nil {
		return PortfolioTx{}, err
	}
	if count >= MaxPortfolioTx {
		return PortfolioTx{}, ErrTooManyTx
	}
	if tx.Currency == "" {
		tx.Currency = CurrencyUSD
	}
	tx.ExecutedAt = tx.ExecutedAt.UTC().Truncate(time.Microsecond)
	tx.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	err := s.db.QueryRowContext(ctx, s.rb(`
INSERT INTO portfolio_tx(user_key, asset_id, side, quantity, price, currency, executed_at, note, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`),
		userKey, tx.AssetID, tx.Side, tx.Quantity, tx.Price, tx.Currency, s.ts(tx.ExecutedAt), tx.Note, s.ts(tx.CreatedAt)).Scan(&tx.ID)
	if err != nil {
		return PortfolioTx{}, fmt.Errorf("guardar operación: %w", err)
	}
	return tx, nil
}

// PortfolioTxs devuelve las operaciones de un usuario en orden cronológico
// (a igual fecha, en el orden en que se cargaron).
func (s *Store) PortfolioTxs(ctx context.Context, userKey string) ([]PortfolioTx, error) {
	rows, err := s.db.QueryContext(ctx, s.rb(`
SELECT id, asset_id, side, quantity, price, currency, executed_at, note, created_at
FROM portfolio_tx WHERE user_key = ? ORDER BY executed_at, id`), userKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	txs := make([]PortfolioTx, 0)
	for rows.Next() {
		var tx PortfolioTx
		var executedAt, createdAt dbTime
		if err := rows.Scan(&tx.ID, &tx.AssetID, &tx.Side, &tx.Quantity, &tx.Price, &tx.Currency,
			&executedAt, &tx.Note, &createdAt); err != nil {
			return nil, err
		}
		tx.ExecutedAt, tx.CreatedAt = executedAt.Time, createdAt.Time
		txs = append(txs, tx)
	}
	return txs, rows.Err()
}

// DeletePortfolioTx borra una operación del usuario. ErrNotFound si no existe
// o es de otra cuenta.
func (s *Store) DeletePortfolioTx(ctx context.Context, userKey string, id int64) error {
	result, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM portfolio_tx WHERE id = ? AND user_key = ?`), id, userKey)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AssetsByIDs devuelve los activos pedidos, indexados por id. Los que no
// existen no aparecen.
func (s *Store) AssetsByIDs(ctx context.Context, ids []string) (map[string]Asset, error) {
	out := make(map[string]Asset, len(ids))
	for _, id := range ids {
		if _, seen := out[id]; seen {
			continue
		}
		asset, err := s.AssetByID(ctx, id)
		if errors.Is(err, ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = asset
	}
	return out, nil
}
