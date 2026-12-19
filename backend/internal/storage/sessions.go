package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Las sesiones se guardan en la base para que sobrevivan a reinicios y deploys
// y para que dos instancias compartan los inicios de sesión. Solo se guarda el
// hash SHA-256 del token: quien lea la base no puede usar las cookies.

// CreateSession registra una sesión nueva.
func (s *Store) CreateSession(ctx context.Context, tokenHash, userKey, userAgent string, expiresAt time.Time) error {
	if len(userAgent) > 255 {
		userAgent = userAgent[:255]
	}
	_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO sessions(token_hash, user_key, user_agent, created_at, expires_at) VALUES(?, ?, ?, ?, ?)`),
		tokenHash, userKey, userAgent, s.ts(time.Now()), s.ts(expiresAt))
	return err
}

// SessionUser devuelve el usuario de una sesión vigente, o ErrNotFound.
func (s *Store) SessionUser(ctx context.Context, tokenHash string, now time.Time) (string, error) {
	var user string
	err := s.db.QueryRowContext(ctx,
		s.rb(`SELECT user_key FROM sessions WHERE token_hash = ? AND expires_at > ?`),
		tokenHash, s.ts(now)).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return user, err
}

// DeleteSession cierra una sesión.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM sessions WHERE token_hash = ?`), tokenHash)
	return err
}

// CleanupSessions borra las sesiones vencidas y devuelve cuántas quitó.
func (s *Store) CleanupSessions(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM sessions WHERE expires_at <= ?`), s.ts(now))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Indicator es el valor diario de un indicador de mercado (miedo y codicia…).
type Indicator struct {
	Name      string
	Date      string // YYYY-MM-DD
	Value     float64
	Label     string
	Source    string
	UpdatedAt time.Time
}

// SaveIndicator guarda o actualiza el valor del día de un indicador.
func (s *Store) SaveIndicator(ctx context.Context, indicator Indicator) error {
	_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO indicators(name, date, value, label, source, updated_at) VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(name, date) DO UPDATE SET value = excluded.value, label = excluded.label,
 source = excluded.source, updated_at = excluded.updated_at`),
		indicator.Name, indicator.Date, indicator.Value, indicator.Label, indicator.Source, s.ts(indicator.UpdatedAt))
	return err
}

// LatestIndicator devuelve el último valor guardado de un indicador, o ErrNotFound.
func (s *Store) LatestIndicator(ctx context.Context, name string) (Indicator, error) {
	var indicator Indicator
	var date dbDate
	var updatedAt dbTime
	err := s.db.QueryRowContext(ctx, s.rb(`
SELECT name, date, value, label, source, updated_at FROM indicators
WHERE name = ? ORDER BY date DESC LIMIT 1`), name).Scan(
		&indicator.Name, &date, &indicator.Value, &indicator.Label, &indicator.Source, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Indicator{}, ErrNotFound
	}
	indicator.Date, indicator.UpdatedAt = string(date), updatedAt.Time
	return indicator, err
}
