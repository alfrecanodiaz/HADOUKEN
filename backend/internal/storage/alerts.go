package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Tablas de la fase 6 (ver migrations/*alertas.sql):
//
//   - alerts: una alerta por fila, con sus canales separados por coma.
//   - alert_events: un disparo por canal, con el texto enviado y el resultado.
//   - push_subscriptions: navegadores suscriptos a Web Push.
//   - telegram_links y telegram_link_codes: chat de Telegram de cada cuenta.
//   - worker_state: valores chicos que los workers guardan entre vueltas.

// Tipos de objetivo de una alerta.
const (
	AlertAsset    = "asset"
	AlertCurrency = "currency"
)

// Condiciones de una alerta.
const (
	ConditionAbove     = "above"
	ConditionBelow     = "below"
	ConditionChangePct = "change_pct"
)

// Fuentes del dato de una alerta de divisa: oficial del BCP, mejor venta o
// mejor compra de las casas de cambio. Las alertas de cripto no llevan fuente.
const (
	AlertSourceBCP  = "BCP"
	AlertSourceSell = "sell"
	AlertSourceBuy  = "buy"
)

// Canales de envío.
const (
	ChannelPush     = "push"
	ChannelTelegram = "telegram"
)

// Límites por cuenta: evitan que una cuenta llene la base o dispare cientos de avisos.
const (
	MaxAlertsPerUser = 50
	MaxPushPerUser   = 10
)

// ErrTooManyAlerts se devuelve al superar MaxAlertsPerUser.
var ErrTooManyAlerts = errors.New("demasiadas alertas")

// Alert es una alerta de precio de una cripto o de una divisa en guaraníes.
type Alert struct {
	ID         int64      `json:"id"`
	UserKey    string     `json:"-"`
	TargetKind string     `json:"target_kind"`
	Target     string     `json:"target"`
	Source     string     `json:"source"`
	Condition  string     `json:"condition"`
	Value      float64    `json:"value"`
	BaseValue  float64    `json:"base_value"`
	Channels   []string   `json:"channels"`
	Active     bool       `json:"active"`
	Armed      bool       `json:"armed"`
	LastValue  float64    `json:"last_value"`
	CreatedAt  time.Time  `json:"created_at"`
	LastFired  *time.Time `json:"last_triggered_at,omitempty"`
}

// AlertEvent es un aviso enviado (o que se intentó enviar) por un canal.
type AlertEvent struct {
	ID          int64      `json:"id"`
	AlertID     int64      `json:"alert_id"`
	TriggeredAt time.Time  `json:"triggered_at"`
	Value       float64    `json:"value"`
	Channel     string     `json:"channel"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	Error       string     `json:"error,omitempty"`
}

// PushSubscription es un navegador suscripto a Web Push.
type PushSubscription struct {
	ID       int64
	UserKey  string
	Endpoint string
	P256dh   string
	Auth     string
}

// TelegramLink es el chat de Telegram vinculado a una cuenta.
type TelegramLink struct {
	ChatID   int64     `json:"-"`
	ChatName string    `json:"chat_name"`
	LinkedAt time.Time `json:"linked_at"`
}

const alertColumns = `id, user_key, target_kind, target, source, condition, value, base_value, channels,
active, armed, last_value, created_at, last_triggered_at`

func scanAlert(row interface{ Scan(...any) error }) (Alert, error) {
	var alert Alert
	var channels string
	var createdAt, fired dbTime
	if err := row.Scan(&alert.ID, &alert.UserKey, &alert.TargetKind, &alert.Target, &alert.Source,
		&alert.Condition, &alert.Value, &alert.BaseValue, &channels, &alert.Active, &alert.Armed,
		&alert.LastValue, &createdAt, &fired); err != nil {
		return Alert{}, err
	}
	alert.Channels = splitChannels(channels)
	alert.CreatedAt = createdAt.Time
	if !fired.IsZero() {
		at := fired.Time
		alert.LastFired = &at
	}
	return alert, nil
}

func splitChannels(value string) []string {
	out := []string{}
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// CreateAlert guarda una alerta nueva, armada. BaseValue es el valor de
// referencia (el dato al crearla) que usa la condición «cambia %».
func (s *Store) CreateAlert(ctx context.Context, alert Alert) (Alert, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, s.rb(`SELECT COUNT(*) FROM alerts WHERE user_key = ?`), alert.UserKey).Scan(&count); err != nil {
		return Alert{}, err
	}
	if count >= MaxAlertsPerUser {
		return Alert{}, ErrTooManyAlerts
	}
	alert.Active, alert.Armed = true, true
	alert.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	alert.LastValue = alert.BaseValue
	err := s.db.QueryRowContext(ctx, s.rb(`
INSERT INTO alerts(user_key, target_kind, target, source, condition, value, base_value, channels, active, armed, last_value, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`),
		alert.UserKey, alert.TargetKind, alert.Target, alert.Source, alert.Condition, alert.Value, alert.BaseValue,
		strings.Join(alert.Channels, ","), true, true, alert.LastValue, s.ts(alert.CreatedAt)).Scan(&alert.ID)
	if err != nil {
		return Alert{}, fmt.Errorf("guardar alerta: %w", err)
	}
	return alert, nil
}

// Alerts devuelve las alertas de una cuenta, de la más nueva a la más vieja.
func (s *Store) Alerts(ctx context.Context, userKey string) ([]Alert, error) {
	return s.queryAlerts(ctx, `SELECT `+alertColumns+` FROM alerts WHERE user_key = ? ORDER BY id DESC`, userKey)
}

// ActiveAlerts devuelve todas las alertas activas de un tipo de objetivo.
func (s *Store) ActiveAlerts(ctx context.Context, targetKind string) ([]Alert, error) {
	return s.queryAlerts(ctx, `SELECT `+alertColumns+` FROM alerts WHERE target_kind = ? AND active = ? ORDER BY id`, targetKind, true)
}

func (s *Store) queryAlerts(ctx context.Context, query string, args ...any) ([]Alert, error) {
	rows, err := s.db.QueryContext(ctx, s.rb(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	alerts := []Alert{}
	for rows.Next() {
		alert, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}

// AlertByID devuelve una alerta de la cuenta; ErrNotFound si no existe o es de otra.
func (s *Store) AlertByID(ctx context.Context, userKey string, id int64) (Alert, error) {
	alert, err := scanAlert(s.db.QueryRowContext(ctx, s.rb(`SELECT `+alertColumns+` FROM alerts WHERE id = ? AND user_key = ?`), id, userKey))
	if errors.Is(err, sql.ErrNoRows) {
		return Alert{}, ErrNotFound
	}
	return alert, err
}

// SetAlertActive pausa o reactiva una alerta. Al reactivarla queda armada y,
// si se pasa un valor, ese pasa a ser la nueva referencia de «cambia %».
func (s *Store) SetAlertActive(ctx context.Context, userKey string, id int64, active bool, base float64) error {
	query := `UPDATE alerts SET active = ?, armed = ? WHERE id = ? AND user_key = ?`
	args := []any{active, true, id, userKey}
	if active && base > 0 {
		query = `UPDATE alerts SET active = ?, armed = ?, base_value = ?, last_value = ? WHERE id = ? AND user_key = ?`
		args = []any{active, true, base, base, id, userKey}
	}
	result, err := s.db.ExecContext(ctx, s.rb(query), args...)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAlert borra una alerta de la cuenta (y sus avisos).
func (s *Store) DeleteAlert(ctx context.Context, userKey string, id int64) error {
	result, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM alerts WHERE id = ? AND user_key = ?`), id, userKey)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAlertState guarda el resultado de una evaluación: si sigue armada, la
// referencia de «cambia %», el último valor visto y, si se disparó, la hora.
func (s *Store) UpdateAlertState(ctx context.Context, alert Alert) error {
	var fired any
	if alert.LastFired != nil {
		fired = s.ts(*alert.LastFired)
	}
	_, err := s.db.ExecContext(ctx, s.rb(`
UPDATE alerts SET armed = ?, base_value = ?, last_value = ?, last_triggered_at = ? WHERE id = ?`),
		alert.Armed, alert.BaseValue, alert.LastValue, fired, alert.ID)
	return err
}

// AddAlertEvent registra un aviso enviado por un canal.
func (s *Store) AddAlertEvent(ctx context.Context, userKey string, event AlertEvent) error {
	var delivered any
	if event.DeliveredAt != nil {
		delivered = s.ts(*event.DeliveredAt)
	}
	_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO alert_events(alert_id, user_key, triggered_at, value, channel, title, body, delivered_at, error)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		event.AlertID, userKey, s.ts(event.TriggeredAt), event.Value, event.Channel, event.Title, event.Body, delivered, event.Error)
	return err
}

// AlertEvents devuelve los últimos avisos de una cuenta.
func (s *Store) AlertEvents(ctx context.Context, userKey string, limit int) ([]AlertEvent, error) {
	rows, err := s.db.QueryContext(ctx, s.rb(`
SELECT id, alert_id, triggered_at, value, channel, title, body, delivered_at, error
FROM alert_events WHERE user_key = ? ORDER BY triggered_at DESC, id DESC LIMIT ?`), userKey, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []AlertEvent{}
	for rows.Next() {
		var event AlertEvent
		var triggered, delivered dbTime
		if err := rows.Scan(&event.ID, &event.AlertID, &triggered, &event.Value, &event.Channel,
			&event.Title, &event.Body, &delivered, &event.Error); err != nil {
			return nil, err
		}
		event.TriggeredAt = triggered.Time
		if !delivered.IsZero() {
			at := delivered.Time
			event.DeliveredAt = &at
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

// CountAlertEventsSince cuenta los avisos de una cuenta desde una hora (tope anti-spam).
func (s *Store) CountAlertEventsSince(ctx context.Context, userKey string, since time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, s.rb(`SELECT COUNT(DISTINCT alert_id) FROM alert_events WHERE user_key = ? AND triggered_at >= ?`),
		userKey, s.ts(since)).Scan(&count)
	return count, err
}

// CleanupAlertEvents borra los avisos anteriores a una fecha (PLAN.md § 3: 90 días).
func (s *Store) CleanupAlertEvents(ctx context.Context, before time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM alert_events WHERE triggered_at < ?`), s.ts(before))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// SavePushSubscription guarda (o mueve a esta cuenta) la suscripción de un navegador.
func (s *Store) SavePushSubscription(ctx context.Context, sub PushSubscription, userAgent string) error {
	var count int
	if err := s.db.QueryRowContext(ctx, s.rb(`SELECT COUNT(*) FROM push_subscriptions WHERE user_key = ? AND endpoint <> ?`),
		sub.UserKey, sub.Endpoint).Scan(&count); err != nil {
		return err
	}
	if count >= MaxPushPerUser {
		// La más vieja deja lugar: alguien que cambia de navegador no queda trabado.
		if _, err := s.db.ExecContext(ctx, s.rb(`
DELETE FROM push_subscriptions WHERE id = (SELECT id FROM push_subscriptions WHERE user_key = ? ORDER BY id LIMIT 1)`), sub.UserKey); err != nil {
			return err
		}
	}
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO push_subscriptions(user_key, endpoint, p256dh, auth, user_agent, created_at)
VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(endpoint) DO UPDATE SET user_key = excluded.user_key, p256dh = excluded.p256dh,
  auth = excluded.auth, user_agent = excluded.user_agent, failures = 0`),
		sub.UserKey, sub.Endpoint, sub.P256dh, sub.Auth, userAgent, s.ts(time.Now()))
	return err
}

// DeletePushSubscription borra la suscripción de un navegador de la cuenta.
func (s *Store) DeletePushSubscription(ctx context.Context, userKey, endpoint string) error {
	_, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM push_subscriptions WHERE user_key = ? AND endpoint = ?`), userKey, endpoint)
	return err
}

// RemovePushEndpoint borra una suscripción que el servicio de push dio por vencida.
func (s *Store) RemovePushEndpoint(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM push_subscriptions WHERE endpoint = ?`), endpoint)
	return err
}

// PushSubscriptions devuelve los navegadores suscriptos de una cuenta.
func (s *Store) PushSubscriptions(ctx context.Context, userKey string) ([]PushSubscription, error) {
	rows, err := s.db.QueryContext(ctx, s.rb(`
SELECT id, user_key, endpoint, p256dh, auth FROM push_subscriptions WHERE user_key = ? ORDER BY id`), userKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	subs := []PushSubscription{}
	for rows.Next() {
		var sub PushSubscription
		if err := rows.Scan(&sub.ID, &sub.UserKey, &sub.Endpoint, &sub.P256dh, &sub.Auth); err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

// MarkPushResult anota un envío correcto o suma un fallo a la suscripción.
func (s *Store) MarkPushResult(ctx context.Context, id int64, ok bool) error {
	if ok {
		_, err := s.db.ExecContext(ctx, s.rb(`UPDATE push_subscriptions SET last_success_at = ?, failures = 0 WHERE id = ?`), s.ts(time.Now()), id)
		return err
	}
	_, err := s.db.ExecContext(ctx, s.rb(`UPDATE push_subscriptions SET failures = failures + 1 WHERE id = ?`), id)
	return err
}

// SaveTelegramCode guarda el hash de un código de vinculación (reemplaza los anteriores de la cuenta).
func (s *Store) SaveTelegramCode(ctx context.Context, userKey, codeHash string, expiresAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.rb(`DELETE FROM telegram_link_codes WHERE user_key = ? OR expires_at < ?`), userKey, s.ts(time.Now())); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.rb(`INSERT INTO telegram_link_codes(code_hash, user_key, expires_at) VALUES(?, ?, ?)`),
		codeHash, userKey, s.ts(expiresAt)); err != nil {
		return err
	}
	return tx.Commit()
}

// ConsumeTelegramCode canjea un código vigente: lo borra y vincula el chat a
// su cuenta (si el chat estaba en otra cuenta, pasa a esta). Devuelve la cuenta.
func (s *Store) ConsumeTelegramCode(ctx context.Context, codeHash string, chatID int64, chatName string, now time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var userKey string
	var expires dbTime
	err = tx.QueryRowContext(ctx, s.rb(`SELECT user_key, expires_at FROM telegram_link_codes WHERE code_hash = ?`), codeHash).Scan(&userKey, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, s.rb(`DELETE FROM telegram_link_codes WHERE code_hash = ?`), codeHash); err != nil {
		return "", err
	}
	if now.After(expires.Time) {
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "", ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, s.rb(`DELETE FROM telegram_links WHERE user_key = ? OR chat_id = ?`), userKey, chatID); err != nil {
		return "", err
	}
	if len(chatName) > 80 {
		chatName = chatName[:80]
	}
	if _, err := tx.ExecContext(ctx, s.rb(`INSERT INTO telegram_links(user_key, chat_id, chat_name, linked_at) VALUES(?, ?, ?, ?)`),
		userKey, chatID, chatName, s.ts(now)); err != nil {
		return "", err
	}
	return userKey, tx.Commit()
}

// TelegramLink devuelve el chat vinculado de una cuenta; ErrNotFound si no tiene.
func (s *Store) TelegramLink(ctx context.Context, userKey string) (TelegramLink, error) {
	var link TelegramLink
	var linked dbTime
	err := s.db.QueryRowContext(ctx, s.rb(`SELECT chat_id, chat_name, linked_at FROM telegram_links WHERE user_key = ?`), userKey).
		Scan(&link.ChatID, &link.ChatName, &linked)
	if errors.Is(err, sql.ErrNoRows) {
		return TelegramLink{}, ErrNotFound
	}
	link.LinkedAt = linked.Time
	return link, err
}

// DeleteTelegramLink desvincula Telegram de una cuenta.
func (s *Store) DeleteTelegramLink(ctx context.Context, userKey string) error {
	_, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM telegram_links WHERE user_key = ?`), userKey)
	return err
}

// DeleteTelegramChat desvincula un chat (cuando la persona escribe /stop o bloquea el bot).
func (s *Store) DeleteTelegramChat(ctx context.Context, chatID int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, s.rb(`DELETE FROM telegram_links WHERE chat_id = ?`), chatID)
	if err != nil {
		return false, err
	}
	n, _ := result.RowsAffected()
	return n > 0, nil
}

// WorkerState lee un valor guardado por un worker ("" si no hay).
func (s *Store) WorkerState(ctx context.Context, name string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, s.rb(`SELECT value FROM worker_state WHERE name = ?`), name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// SetWorkerState guarda un valor de un worker.
func (s *Store) SetWorkerState(ctx context.Context, name, value string) error {
	_, err := s.db.ExecContext(ctx, s.rb(`
INSERT INTO worker_state(name, value, updated_at) VALUES(?, ?, ?)
ON CONFLICT(name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`),
		name, value, s.ts(time.Now()))
	return err
}
