package alerts

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/storage"
)

// Channel es un medio de entrega de avisos. Cada canal sabe si una cuenta
// tiene destino en él (un navegador suscripto, un chat vinculado), traduce el
// aviso con su plantilla y se encarga de sus propias bajas (suscripción
// vencida, bot bloqueado). El Dispatcher no conoce ningún detalle del canal.
type Channel interface {
	// Name es el nombre guardado en alerts.channels («push», «telegram»).
	Name() string
	// Reachable dice si la cuenta tiene al menos un destino en este canal.
	Reachable(ctx context.Context, userKey string) (bool, error)
	// Send entrega el aviso a todos los destinos de la cuenta en este canal.
	Send(ctx context.Context, userKey string, notice notify.Notice) error
}

// ErrNoDestination indica que la cuenta no tiene destino en el canal.
var ErrNoDestination = errors.New("sin destino en el canal")

// noDestination es un ErrNoDestination con el motivo que ve la persona.
type noDestination string

func (e noDestination) Error() string        { return string(e) }
func (e noDestination) Is(target error) bool { return target == ErrNoDestination }

// SendTimeout es el tiempo máximo de un envío a un destino.
const SendTimeout = 15 * time.Second

// Dispatcher reparte un aviso por los canales de una alerta y deja constancia
// de cada envío en alert_events. Es la base común de todos los canales.
type Dispatcher struct {
	store    *storage.Store
	channels []Channel
	now      func() time.Time
}

// NewDispatcher arma el despachador con los canales configurados (los nil se
// ignoran: un canal sin claves no existe para el resto del sistema).
func NewDispatcher(store *storage.Store, now func() time.Time, channels ...Channel) *Dispatcher {
	d := &Dispatcher{store: store, now: now}
	for _, channel := range channels {
		if channel != nil {
			d.channels = append(d.channels, channel)
		}
	}
	return d
}

// Has dice si el canal está configurado.
func (d *Dispatcher) Has(name string) bool {
	return d.channel(name) != nil
}

// Empty dice si no hay ningún canal configurado.
func (d *Dispatcher) Empty() bool { return len(d.channels) == 0 }

func (d *Dispatcher) channel(name string) Channel {
	for _, channel := range d.channels {
		if channel.Name() == name {
			return channel
		}
	}
	return nil
}

// send entrega por un canal, con reintento si el servicio pide esperar poco.
func (d *Dispatcher) send(ctx context.Context, name, userKey string, notice notify.Notice) error {
	channel := d.channel(name)
	if channel == nil {
		return ErrDisabled
	}
	return notify.Retry(ctx, func() error { return channel.Send(ctx, userKey, notice) })
}

// Deliver manda el aviso de una alerta por cada uno de sus canales y registra
// un alert_event por canal, con la hora de entrega o el error.
func (d *Dispatcher) Deliver(ctx context.Context, alert storage.Alert, notice notify.Notice, value float64) {
	notice, err := notice.Normalize()
	if err != nil {
		slog.Warn("aviso inválido", "alerta", alert.ID, "error", err)
		return
	}
	triggered := d.now().UTC()
	for _, name := range alert.Channels {
		err := d.send(ctx, name, alert.UserKey, notice)
		event := storage.AlertEvent{AlertID: alert.ID, TriggeredAt: triggered, Value: value, Channel: name, Title: notice.Title, Body: notice.Body()}
		if err != nil {
			event.Error = userError(err)
		} else {
			at := d.now().UTC()
			event.DeliveredAt = &at
		}
		if err := d.store.AddAlertEvent(ctx, alert.UserKey, event); err != nil {
			slog.Warn("no se pudo registrar el aviso", "alerta", alert.ID, "error", err)
		}
	}
	slog.Info("alerta disparada", "alerta", alert.ID, "canales", strings.Join(alert.Channels, ","))
}

// Test manda un aviso por cada canal donde la cuenta tiene destino y devuelve
// el resultado de cada uno ("" si salió bien). No queda en el historial.
func (d *Dispatcher) Test(ctx context.Context, userKey string, notice notify.Notice) map[string]string {
	results := map[string]string{}
	for _, channel := range d.channels {
		if ok, err := channel.Reachable(ctx, userKey); err != nil || !ok {
			continue
		}
		results[channel.Name()] = ""
		if err := d.send(ctx, channel.Name(), userKey, notice); err != nil {
			results[channel.Name()] = userError(err)
		}
	}
	return results
}

// userError es el texto que ve la persona en el historial.
func userError(err error) string {
	if errors.Is(err, ErrDisabled) {
		return "El canal no está configurado en este servidor."
	}
	return err.Error()
}

// pushChannel entrega por Web Push a todos los navegadores de la cuenta.
type pushChannel struct {
	store *storage.Store
	push  *notify.WebPush
}

func (c *pushChannel) Name() string { return storage.ChannelPush }

func (c *pushChannel) Reachable(ctx context.Context, userKey string) (bool, error) {
	subs, err := c.store.PushSubscriptions(ctx, userKey)
	return len(subs) > 0, err
}

// Send manda a cada navegador. Con que uno reciba alcanza; una suscripción
// que el servicio da por vencida (404/410) se borra.
func (c *pushChannel) Send(ctx context.Context, userKey string, notice notify.Notice) error {
	payload, err := notify.PushPayload(notice)
	if err != nil {
		return err
	}
	subs, err := c.store.PushSubscriptions(ctx, userKey)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		return noDestination("No hay navegadores con las notificaciones activadas.")
	}
	delivered := 0
	var lastErr error
	for _, sub := range subs {
		sendCtx, cancel := context.WithTimeout(ctx, SendTimeout)
		err := notify.Retry(sendCtx, func() error {
			return c.push.Send(sendCtx, notify.Subscription{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, payload)
		})
		cancel()
		switch {
		case err == nil:
			delivered++
			_ = c.store.MarkPushResult(ctx, sub.ID, true)
		case errors.Is(err, notify.ErrSubscriptionGone):
			_ = c.store.RemovePushEndpoint(ctx, sub.Endpoint)
			lastErr = err
		default:
			_ = c.store.MarkPushResult(ctx, sub.ID, false)
			lastErr = err
		}
	}
	if delivered == 0 {
		return lastErr
	}
	return nil
}

// telegramChannel entrega por el bot al chat vinculado de la cuenta.
type telegramChannel struct {
	store     *storage.Store
	bot       *notify.Telegram
	publicURL string
}

func (c *telegramChannel) Name() string { return storage.ChannelTelegram }

func (c *telegramChannel) Reachable(ctx context.Context, userKey string) (bool, error) {
	_, err := c.store.TelegramLink(ctx, userKey)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Send manda al chat vinculado. Si la persona bloqueó el bot, se desvincula.
func (c *telegramChannel) Send(ctx context.Context, userKey string, notice notify.Notice) error {
	link, err := c.store.TelegramLink(ctx, userKey)
	if errors.Is(err, storage.ErrNotFound) {
		return noDestination("Telegram no está vinculado.")
	}
	if err != nil {
		return err
	}
	text, err := notify.TelegramHTML(notice, c.publicURL)
	if err != nil {
		return err
	}
	sendCtx, cancel := context.WithTimeout(ctx, SendTimeout)
	defer cancel()
	err = c.bot.SendMessage(sendCtx, link.ChatID, text, notify.ParseModeHTML)
	if errors.Is(err, notify.ErrChatBlocked) {
		_, _ = c.store.DeleteTelegramChat(ctx, link.ChatID)
	}
	return err
}
