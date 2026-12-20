// Package alerts evalúa las alertas de precio (fase 6) y manda los avisos por
// Web Push y por Telegram. Lo llama el syncer después de cada sincronización,
// dentro del lock de los workers, así que con varias instancias evalúa una sola.
package alerts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"agente-hadoken/backend/internal/market"
	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/storage"
)

// Anti-spam (DESIGN y PLAN § fase 6):
const (
	// ReArmMargin: una alerta de «sube de» o «baja de» que ya avisó se vuelve a
	// armar recién cuando el precio vuelve a cruzar el umbral por este margen.
	// Así un precio que oscila justo en el valor no manda un aviso por minuto.
	ReArmMargin = 0.005
	// MinGap es el tiempo mínimo entre dos avisos de la misma alerta.
	MinGap = 30 * time.Minute
	// MaxPerHour es el máximo de alertas que pueden avisarle a una cuenta en una hora.
	MaxPerHour = 20
	// LinkCodeTTL es cuánto vale un enlace para vincular Telegram.
	LinkCodeTTL = 15 * time.Minute
)

// ErrDisabled indica que el canal no está configurado en este servidor.
var ErrDisabled = errors.New("canal no configurado")

// CurrencyNames son las divisas con alerta en guaraníes.
var CurrencyNames = map[string]string{
	"USD": "Dólar", "BRL": "Real", "ARS": "Peso argentino", "EUR": "Euro", "USDT": "USDT",
}

// Engine evalúa alertas y envía avisos.
type Engine struct {
	store    *storage.Store
	push     *notify.WebPush
	telegram *notify.Telegram
	// publicURL (PUBLIC_BASE_URL) arma enlaces absolutos en Telegram; vacío, van sin enlace.
	publicURL string
	// marketSource nombra la fuente de los precios cripto (CoinGecko o Binance).
	marketSource func() string
	now          func() time.Time

	botMu   sync.Mutex
	botName string
	evalMu  sync.Mutex
}

// New arma el motor. push y telegram pueden ser nil si el canal no está configurado.
func New(store *storage.Store, push *notify.WebPush, telegram *notify.Telegram, publicURL string, marketSource func() string) *Engine {
	if marketSource == nil {
		marketSource = func() string { return "CoinGecko" }
	}
	return &Engine{
		store: store, push: push, telegram: telegram,
		publicURL: strings.TrimRight(publicURL, "/"), marketSource: marketSource, now: time.Now,
	}
}

// Enabled dice si hay al menos un canal: sin ninguno, las alertas quedan ocultas.
func (e *Engine) Enabled() bool { return e != nil && (e.push != nil || e.telegram != nil) }

// PushEnabled y TelegramEnabled dicen qué canales configuró el servidor.
func (e *Engine) PushEnabled() bool     { return e != nil && e.push != nil }
func (e *Engine) TelegramEnabled() bool { return e != nil && e.telegram != nil }

// Push es el emisor de Web Push (nil si no está configurado).
func (e *Engine) Push() *notify.WebPush { return e.push }

// Reading es el valor actual de un objetivo, con su nombre y su fuente.
type Reading struct {
	Value  float64 `json:"value"`
	Name   string  `json:"name"`
	Symbol string  `json:"symbol,omitempty"`
	Image  string  `json:"image,omitempty"`
	Source string  `json:"source"`
	// Where es la casa de cambio del mejor precio (solo alertas de casas).
	Where string `json:"where,omitempty"`
	Stale bool   `json:"stale,omitempty"`
}

// Read devuelve el valor actual del objetivo de una alerta. ok = false si
// todavía no hay dato (por ejemplo, la pizarra de casas está vacía o vieja).
func (e *Engine) Read(ctx context.Context, kind, target, source string) (Reading, bool, error) {
	if kind == storage.AlertAsset {
		asset, err := e.store.AssetByID(ctx, target)
		if errors.Is(err, storage.ErrNotFound) {
			return Reading{}, false, nil
		}
		if err != nil {
			return Reading{}, false, err
		}
		return Reading{Value: asset.Price, Name: asset.Name, Symbol: asset.Symbol, Image: asset.Image, Source: e.marketSource()}, asset.Price > 0, nil
	}
	name := CurrencyNames[target]
	if source == storage.AlertSourceBCP {
		quotes, err := e.store.FXQuotes(ctx, storage.ProviderBCP)
		if err != nil {
			return Reading{}, false, err
		}
		for _, quote := range quotes {
			if quote.Base == target && quote.Rate > 0 {
				return Reading{Value: quote.Rate, Name: name + " oficial BCP", Symbol: target, Source: "BCP vía Frankfurter"}, true, nil
			}
		}
		return Reading{Name: name + " oficial BCP", Symbol: target, Source: "BCP vía Frankfurter"}, false, nil
	}
	quotes, err := e.store.LatestExchangeQuotes(ctx, target)
	if err != nil {
		return Reading{}, false, err
	}
	board := market.BuildBoard(target, quotes, e.now().UTC())
	reading := Reading{Symbol: target}
	var row *market.BoardRow
	if source == storage.AlertSourceSell {
		reading.Name = name + " en casas (mejor venta)"
		row = board.BestSell
	} else {
		reading.Name = name + " en casas (mejor compra)"
		row = board.BestBuy
	}
	if row == nil {
		return reading, false, nil
	}
	reading.Source, reading.Where, reading.Stale = row.SourceName, row.Name, board.Stale
	if source == storage.AlertSourceSell {
		reading.Value = row.Sell
	} else {
		reading.Value = row.Buy
	}
	// Un dato viejo (más de 3 h) se muestra, pero no dispara avisos.
	return reading, reading.Value > 0 && !board.Stale, nil
}

// Decision es el resultado de evaluar una alerta con un valor nuevo.
type Decision struct {
	Fire bool
	// Change es la variación en % desde la referencia (solo «cambia %»).
	Change float64
	// Reference es el valor de referencia antes del aviso (solo «cambia %»).
	Reference float64
}

// Check decide si una alerta avisa con el valor actual y devuelve la alerta con
// su estado actualizado (armada, referencia, último valor y hora del aviso).
// Es pura: no toca la base ni manda nada.
func Check(alert storage.Alert, current float64, now time.Time) (storage.Alert, Decision) {
	decision := Decision{}
	if current <= 0 || math.IsNaN(current) || math.IsInf(current, 0) {
		return alert, decision
	}
	alert.LastValue = current
	cooling := alert.LastFired != nil && now.Sub(*alert.LastFired) < MinGap
	switch alert.Condition {
	case storage.ConditionAbove:
		if !alert.Armed {
			alert.Armed = current < alert.Value*(1-ReArmMargin)
		} else if current >= alert.Value && !cooling {
			decision.Fire = true
			alert.Armed = false
		}
	case storage.ConditionBelow:
		if !alert.Armed {
			alert.Armed = current > alert.Value*(1+ReArmMargin)
		} else if current <= alert.Value && !cooling {
			decision.Fire = true
			alert.Armed = false
		}
	case storage.ConditionChangePct:
		if alert.BaseValue <= 0 {
			alert.BaseValue = current
			return alert, decision
		}
		change := (current - alert.BaseValue) / alert.BaseValue * 100
		if math.Abs(change) >= alert.Value && !cooling {
			decision.Fire, decision.Change, decision.Reference = true, change, alert.BaseValue
			// La próxima vez cuenta desde acá: otro aviso pide otro movimiento igual.
			alert.BaseValue = current
		}
	}
	if decision.Fire {
		at := now.UTC().Truncate(time.Microsecond)
		alert.LastFired = &at
	}
	return alert, decision
}

// Message arma el título y el texto de un aviso.
func Message(alert storage.Alert, reading Reading, decision Decision) notify.Message {
	format := formatUSD
	if alert.TargetKind == storage.AlertCurrency {
		format = formatPYG
	}
	var title string
	switch alert.Condition {
	case storage.ConditionAbove:
		title = fmt.Sprintf("%s superó %s", reading.Name, format(alert.Value))
	case storage.ConditionBelow:
		title = fmt.Sprintf("%s bajó de %s", reading.Name, format(alert.Value))
	default:
		verb := "subió"
		if decision.Change < 0 {
			verb = "bajó"
		}
		title = fmt.Sprintf("%s %s %s desde %s", reading.Name, verb, formatPercent(decision.Change), format(decision.Reference))
	}
	body := "Ahora " + format(reading.Value)
	if reading.Where != "" {
		body += " en " + reading.Where
	}
	body += " · " + reading.Source + ". Datos informativos, no asesoramiento financiero."
	return notify.Message{Title: title, Body: body, URL: TargetPath(alert.TargetKind, alert.Target), Tag: "alerta-" + strconv.FormatInt(alert.ID, 10)}
}

// TargetPath es la página de la app que abre el aviso.
func TargetPath(kind, target string) string {
	if kind == storage.AlertAsset {
		return "/moneda/" + target
	}
	return "/#divisas"
}

// Evaluate revisa las alertas activas de un tipo (asset después de cada
// sincronización cripto, currency después del BCP y de las casas).
func (e *Engine) Evaluate(ctx context.Context, kind string) {
	if !e.Enabled() {
		return
	}
	e.evalMu.Lock()
	defer e.evalMu.Unlock()
	alerts, err := e.store.ActiveAlerts(ctx, kind)
	if err != nil {
		slog.Warn("no se pudieron leer las alertas", "tipo", kind, "error", err)
		return
	}
	type key struct{ target, source string }
	readings := map[key]Reading{}
	available := map[key]bool{}
	now := e.now()
	for _, alert := range alerts {
		if ctx.Err() != nil {
			return
		}
		k := key{alert.Target, alert.Source}
		if _, seen := readings[k]; !seen {
			reading, ok, err := e.Read(ctx, alert.TargetKind, alert.Target, alert.Source)
			if err != nil {
				slog.Warn("no se pudo leer el valor de una alerta", "objetivo", alert.Target, "error", err)
			}
			readings[k], available[k] = reading, ok && err == nil
		}
		if !available[k] {
			continue
		}
		reading := readings[k]
		updated, decision := Check(alert, reading.Value, now)
		if decision.Fire {
			count, err := e.store.CountAlertEventsSince(ctx, alert.UserKey, now.Add(-time.Hour))
			// Los avisos de esta misma vuelta ya están en alert_events: el conteo los incluye.
			if err == nil && count >= MaxPerHour {
				// Tope por cuenta: la alerta queda armada y vuelve a probar en la próxima vuelta.
				slog.Warn("tope de avisos por hora alcanzado", "alerta", alert.ID)
				continue
			}
			e.deliver(ctx, updated, Message(updated, reading, decision), reading.Value)
		}
		if err := e.store.UpdateAlertState(ctx, updated); err != nil {
			slog.Warn("no se pudo guardar el estado de una alerta", "alerta", alert.ID, "error", err)
		}
	}
}

// deliver manda el aviso por cada canal de la alerta y deja constancia en alert_events.
func (e *Engine) deliver(ctx context.Context, alert storage.Alert, message notify.Message, value float64) {
	now := e.now().UTC()
	for _, channel := range alert.Channels {
		err := e.send(ctx, alert.UserKey, channel, message)
		event := storage.AlertEvent{AlertID: alert.ID, TriggeredAt: now, Value: value, Channel: channel, Title: message.Title, Body: message.Body}
		if err != nil {
			event.Error = err.Error()
		} else {
			at := e.now().UTC()
			event.DeliveredAt = &at
		}
		if err := e.store.AddAlertEvent(ctx, alert.UserKey, event); err != nil {
			slog.Warn("no se pudo registrar el aviso", "alerta", alert.ID, "error", err)
		}
	}
	slog.Info("alerta disparada", "alerta", alert.ID, "canales", strings.Join(alert.Channels, ","))
}

// send manda un aviso a una cuenta por un canal.
func (e *Engine) send(ctx context.Context, userKey, channel string, message notify.Message) error {
	switch channel {
	case storage.ChannelPush:
		if e.push == nil {
			return ErrDisabled
		}
		subs, err := e.store.PushSubscriptions(ctx, userKey)
		if err != nil {
			return err
		}
		if len(subs) == 0 {
			return errors.New("no hay navegadores con las notificaciones activadas")
		}
		delivered := 0
		var lastErr error
		for _, sub := range subs {
			sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := e.push.Send(sendCtx, notify.Subscription{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, message)
			cancel()
			switch {
			case err == nil:
				delivered++
				_ = e.store.MarkPushResult(ctx, sub.ID, true)
			case errors.Is(err, notify.ErrSubscriptionGone):
				_ = e.store.RemovePushEndpoint(ctx, sub.Endpoint)
				lastErr = err
			default:
				_ = e.store.MarkPushResult(ctx, sub.ID, false)
				lastErr = err
			}
		}
		if delivered == 0 {
			return lastErr
		}
		return nil
	case storage.ChannelTelegram:
		if e.telegram == nil {
			return ErrDisabled
		}
		link, err := e.store.TelegramLink(ctx, userKey)
		if errors.Is(err, storage.ErrNotFound) {
			return errors.New("Telegram no está vinculado")
		}
		if err != nil {
			return err
		}
		sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		err = e.telegram.SendMessage(sendCtx, link.ChatID, e.telegramText(message))
		if errors.Is(err, notify.ErrChatBlocked) {
			_, _ = e.store.DeleteTelegramChat(ctx, link.ChatID)
		}
		return err
	}
	return fmt.Errorf("canal desconocido %q", channel)
}

func (e *Engine) telegramText(message notify.Message) string {
	text := message.Title + "\n" + message.Body
	if e.publicURL != "" && message.URL != "" {
		text += "\n" + e.publicURL + message.URL
	}
	return text
}

// SendTest manda un aviso de prueba por los canales que tenga la cuenta y
// devuelve el resultado de cada uno ("" si salió bien).
func (e *Engine) SendTest(ctx context.Context, userKey string) map[string]string {
	message := notify.Message{
		Title: "Aviso de prueba de Hadouken",
		Body:  "Si ves esto, tus alertas te van a llegar por acá.",
		URL:   "/alertas", Tag: "alerta-prueba",
	}
	results := map[string]string{}
	if e.push != nil {
		if subs, err := e.store.PushSubscriptions(ctx, userKey); err == nil && len(subs) > 0 {
			results[storage.ChannelPush] = errText(e.send(ctx, userKey, storage.ChannelPush, message))
		}
	}
	if e.telegram != nil {
		if _, err := e.store.TelegramLink(ctx, userKey); err == nil {
			results[storage.ChannelTelegram] = errText(e.send(ctx, userKey, storage.ChannelTelegram, message))
		}
	}
	return results
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// BotUsername devuelve el usuario del bot (lo pregunta una vez a Telegram).
func (e *Engine) BotUsername(ctx context.Context) (string, error) {
	if e.telegram == nil {
		return "", ErrDisabled
	}
	e.botMu.Lock()
	defer e.botMu.Unlock()
	if e.botName != "" {
		return e.botName, nil
	}
	name, err := e.telegram.BotUsername(ctx)
	if err != nil {
		return "", err
	}
	e.botName = name
	return name, nil
}

// LinkTelegram crea un código de un solo uso y devuelve el enlace que abre el
// bot con ese código. Al tocar «Iniciar» en Telegram, el worker vincula el chat.
func (e *Engine) LinkTelegram(ctx context.Context, userKey string) (string, time.Time, error) {
	bot, err := e.BotUsername(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	expires := e.now().Add(LinkCodeTTL).UTC()
	if err := e.store.SaveTelegramCode(ctx, userKey, hashCode(code), expires); err != nil {
		return "", time.Time{}, err
	}
	return notify.StartLink(bot, code), expires, nil
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// telegramOffsetKey guarda en worker_state el próximo update a leer.
const telegramOffsetKey = "telegram:offset"

// RunTelegram atiende los mensajes del bot (long polling) hasta que se cierra
// el contexto: /start <código> vincula el chat y /stop lo desvincula. Corre
// como worker, dentro del lock: Telegram no admite dos getUpdates a la vez.
func (e *Engine) RunTelegram(ctx context.Context) {
	if e.telegram == nil {
		return
	}
	if err := e.telegram.DeleteWebhook(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("Telegram: no se pudo apagar el webhook", "error", err)
	}
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		if err := e.PollTelegram(ctx, 25*time.Second); err != nil && ctx.Err() == nil {
			slog.Warn("Telegram: no se pudieron leer los mensajes", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 5*time.Minute)
			continue
		}
		backoff = 5 * time.Second
	}
}

// PollTelegram lee una tanda de mensajes y los atiende.
func (e *Engine) PollTelegram(ctx context.Context, wait time.Duration) error {
	stored, err := e.store.WorkerState(ctx, telegramOffsetKey)
	if err != nil {
		return err
	}
	offset, _ := strconv.ParseInt(stored, 10, 64)
	updates, err := e.telegram.Updates(ctx, offset, wait)
	if err != nil {
		return err
	}
	for _, update := range updates {
		e.handleUpdate(ctx, update)
		offset = update.UpdateID + 1
	}
	if len(updates) > 0 {
		return e.store.SetWorkerState(ctx, telegramOffsetKey, strconv.FormatInt(offset, 10))
	}
	return nil
}

func (e *Engine) handleUpdate(ctx context.Context, update notify.TelegramUpdate) {
	if update.Message == nil || update.Message.Chat.Type != "private" {
		return
	}
	chat := update.Message.Chat
	text := strings.TrimSpace(update.Message.Text)
	reply := ""
	switch {
	case strings.HasPrefix(text, "/start"):
		code := strings.TrimSpace(strings.TrimPrefix(text, "/start"))
		if code == "" {
			reply = "Hola. Para recibir tus alertas acá, entrá a Hadouken, abrí Alertas y tocá «Vincular Telegram»."
			break
		}
		_, err := e.store.ConsumeTelegramCode(ctx, hashCode(code), chat.ID, notify.ChatName(chat), e.now())
		switch {
		case err == nil:
			reply = "Listo, tus alertas de Hadouken te van a llegar por acá. Para dejar de recibirlas escribí /stop."
		case errors.Is(err, storage.ErrNotFound):
			reply = "El enlace venció o ya se usó. Generá uno nuevo desde Alertas, en Hadouken."
		default:
			slog.Warn("Telegram: no se pudo vincular un chat", "error", err)
			reply = "No pudimos vincular este chat. Probá de nuevo en unos minutos."
		}
	case text == "/stop":
		removed, err := e.store.DeleteTelegramChat(ctx, chat.ID)
		switch {
		case err != nil:
			reply = "No pudimos desvincular este chat. Probá de nuevo en unos minutos."
		case removed:
			reply = "Listo, ya no vas a recibir alertas por acá."
		default:
			reply = "Este chat no estaba vinculado a ninguna cuenta."
		}
	default:
		reply = "Este bot solo manda las alertas que creás en Hadouken. Para dejar de recibirlas escribí /stop."
	}
	if err := e.telegram.SendMessage(ctx, chat.ID, reply); err != nil && ctx.Err() == nil {
		slog.Warn("Telegram: no se pudo responder", "error", err)
	}
}

// EventRetention es cuánto se guardan los avisos enviados (PLAN.md § 3).
const EventRetention = 90 * 24 * time.Hour

// CleanupEvents borra los avisos de más de 90 días.
func (e *Engine) CleanupEvents(ctx context.Context) {
	if removed, err := e.store.CleanupAlertEvents(ctx, e.now().Add(-EventRetention)); err != nil {
		slog.Warn("no se pudieron borrar los avisos viejos", "error", err)
	} else if removed > 0 {
		slog.Info("avisos viejos borrados", "cantidad", removed)
	}
}
