package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrEmailTaken se devuelve al registrar un correo que ya tiene cuenta.
var ErrEmailTaken = errors.New("correo ya registrado")

// ErrNotFound se devuelve cuando no existe el registro buscado.
var ErrNotFound = errors.New("no encontrado")

type User struct {
	ID           int64     `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

// CreateUser guarda una cuenta nueva. El correo se normaliza en minúsculas.
func (s *Store) CreateUser(ctx context.Context, email, passwordHash string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	now := time.Now().UTC()
	var id int64
	err := s.db.QueryRowContext(ctx,
		s.rb(`INSERT INTO users(email, password_hash, created_at) VALUES(?, ?, ?) RETURNING id`),
		email, passwordHash, s.ts(now)).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return User{}, ErrEmailTaken
		}
		return User{}, fmt.Errorf("crear usuario: %w", err)
	}
	return User{ID: id, Email: email, PasswordHash: passwordHash, CreatedAt: now}, nil
}

// UserByEmail busca una cuenta por correo, sin distinguir mayúsculas.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	var user User
	var createdAt dbTime
	err := s.db.QueryRowContext(ctx,
		s.rb(`SELECT id, email, password_hash, created_at FROM users WHERE lower(email) = ?`),
		strings.ToLower(strings.TrimSpace(email))).Scan(&user.ID, &user.Email, &user.PasswordHash, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	user.CreatedAt = createdAt.Time
	return user, nil
}

// FavoriteIDs devuelve los activos marcados por un usuario, del más reciente al más viejo.
func (s *Store) FavoriteIDs(ctx context.Context, userKey string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		s.rb(`SELECT asset_id FROM favorites WHERE user_key = ? ORDER BY created_at DESC`), userKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// AddFavorite marca un activo existente. Devuelve ErrNotFound si el activo no existe.
func (s *Store) AddFavorite(ctx context.Context, userKey, assetID string) error {
	var exists int
	if err := s.db.QueryRowContext(ctx, s.rb(`SELECT COUNT(*) FROM assets WHERE id = ?`), assetID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	_, err := s.db.ExecContext(ctx,
		s.rb(`INSERT INTO favorites(user_key, asset_id, created_at) VALUES(?, ?, ?) ON CONFLICT DO NOTHING`),
		userKey, assetID, s.ts(time.Now()))
	return err
}

func (s *Store) RemoveFavorite(ctx context.Context, userKey, assetID string) error {
	_, err := s.db.ExecContext(ctx,
		s.rb(`DELETE FROM favorites WHERE user_key = ? AND asset_id = ?`), userKey, assetID)
	return err
}
