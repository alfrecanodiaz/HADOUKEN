package httpapi

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agente-hadoken/backend/internal/alerts"
	"agente-hadoken/backend/internal/storage"
)

// Monedas con alerta según la fuente: el BCP no publica USDT y CriptoYa solo
// publica USDT; las casas (DolarPy, Volpe) cubren las cuatro monedas.
var (
	bcpAlertCurrencies   = map[string]bool{"USD": true, "BRL": true, "ARS": true, "EUR": true}
	casasAlertCurrencies = map[string]bool{"USD": true, "BRL": true, "ARS": true, "EUR": true, "USDT": true}
)

// Rango del porcentaje de «cambia %».
const (
	minChangePct = 0.1
	maxChangePct = 100
)

// alertView es una alerta con el valor actual de su objetivo, para la lista.
type alertView struct {
	storage.Alert
	Current   alerts.Reading `json:"current"`
	Available bool           `json:"available"`
	Path      string         `json:"path"`
}

// requireAlerts responde 404 si el servidor no tiene ningún canal configurado.
func (a *API) requireAlerts(next http.HandlerFunc) http.Handler {
	return a.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.alerts.Enabled() {
			writeError(w, http.StatusNotFound, "Las alertas no están habilitadas en este servidor")
			return
		}
		next(w, r)
	}))
}

func (a *API) alertChannels(r *http.Request, user string) map[string]any {
	ctx := r.Context()
	push := map[string]any{"enabled": a.alerts.PushEnabled()}
	if a.alerts.PushEnabled() {
		push["public_key"] = a.alerts.Push().PublicKey()
		subs, _ := a.store.PushSubscriptions(ctx, user)
		push["subscriptions"] = len(subs)
	}
	telegram := map[string]any{"enabled": a.alerts.TelegramEnabled(), "linked": false}
	if a.alerts.TelegramEnabled() {
		if link, err := a.store.TelegramLink(ctx, user); err == nil {
			telegram["linked"] = true
			telegram["chat_name"] = link.ChatName
			telegram["linked_at"] = link.LinkedAt
		}
	}
	return map[string]any{"push": push, "telegram": telegram}
}

// listAlerts devuelve las alertas de la cuenta con el valor actual de cada
// objetivo, el estado de los canales y los límites.
func (a *API) listAlerts(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	list, err := a.store.Alerts(ctx, user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer tus alertas")
		return
	}
	type key struct{ kind, target, source string }
	cache := map[key]alertView{}
	views := make([]alertView, 0, len(list))
	for _, alert := range list {
		k := key{alert.TargetKind, alert.Target, alert.Source}
		cached, ok := cache[k]
		if !ok {
			reading, available, err := a.alerts.Read(ctx, alert.TargetKind, alert.Target, alert.Source)
			if err != nil {
				slog.Warn("no se pudo leer el valor de una alerta", "error", err)
			}
			cached = alertView{Current: reading, Available: available, Path: alerts.TargetPath(alert.TargetKind, alert.Target)}
			cache[k] = cached
		}
		cached.Alert = alert
		views = append(views, cached)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":    views,
		"channels": a.alertChannels(r, user),
		"limits": map[string]any{
			"max_alerts": storage.MaxAlertsPerUser, "min_gap_minutes": int(alerts.MinGap.Minutes()),
			"rearm_margin": alerts.ReArmMargin, "max_per_hour": alerts.MaxPerHour,
			"min_change_pct": minChangePct, "max_change_pct": maxChangePct,
		},
	})
}

func (a *API) createAlert(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TargetKind string   `json:"target_kind"`
		Target     string   `json:"target"`
		Source     string   `json:"source"`
		Condition  string   `json:"condition"`
		Value      float64  `json:"value"`
		Channels   []string `json:"channels"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	user, _ := a.auth.User(r)
	alert := storage.Alert{UserKey: user, TargetKind: body.TargetKind, Condition: body.Condition, Value: body.Value}
	switch body.TargetKind {
	case storage.AlertAsset:
		alert.Target = strings.TrimSpace(body.Target)
		if alert.Target == "" || len(alert.Target) > 120 {
			writeError(w, http.StatusBadRequest, "Elegí un activo")
			return
		}
	case storage.AlertCurrency:
		currency, _ := currencyParam(body.Target)
		alert.Target, alert.Source = currency, body.Source
		switch body.Source {
		case storage.AlertSourceBCP:
			if !bcpAlertCurrencies[currency] {
				writeError(w, http.StatusBadRequest, "El BCP no publica esa moneda")
				return
			}
		case storage.AlertSourceSell, storage.AlertSourceBuy:
			if !casasAlertCurrencies[currency] {
				writeError(w, http.StatusBadRequest, "No seguimos esa moneda en las casas de cambio")
				return
			}
		default:
			writeError(w, http.StatusBadRequest, "Elegí la fuente: BCP o casas de cambio")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "Elegí un activo o una moneda")
		return
	}
	if math.IsNaN(body.Value) || math.IsInf(body.Value, 0) || body.Value <= 0 || body.Value > 1e13 {
		writeError(w, http.StatusBadRequest, "Escribí un valor mayor a cero")
		return
	}
	switch body.Condition {
	case storage.ConditionAbove, storage.ConditionBelow:
	case storage.ConditionChangePct:
		if body.Value < minChangePct || body.Value > maxChangePct {
			writeError(w, http.StatusBadRequest, "El porcentaje va de 0,1 a 100")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "Elegí una condición")
		return
	}
	for _, channel := range body.Channels {
		if slices.Contains(alert.Channels, channel) {
			continue
		}
		if (channel == storage.ChannelPush && a.alerts.PushEnabled()) || (channel == storage.ChannelTelegram && a.alerts.TelegramEnabled()) {
			alert.Channels = append(alert.Channels, channel)
			continue
		}
		writeError(w, http.StatusBadRequest, "Ese canal no está disponible")
		return
	}
	if len(alert.Channels) == 0 {
		writeError(w, http.StatusBadRequest, "Elegí al menos un canal para el aviso")
		return
	}
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	reading, available, err := a.alerts.Read(ctx, alert.TargetKind, alert.Target, alert.Source)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el valor actual")
		return
	}
	if alert.TargetKind == storage.AlertAsset && reading.Name == "" {
		writeError(w, http.StatusNotFound, "No existe ese activo")
		return
	}
	if reading.Value > 0 {
		// Una alerta que ya se cumple al crearla avisaría en el acto: se pide otro valor.
		if alert.Condition == storage.ConditionAbove && reading.Value >= alert.Value {
			writeError(w, http.StatusBadRequest, "Ya está por encima de ese valor: elegí uno mayor al actual")
			return
		}
		if alert.Condition == storage.ConditionBelow && reading.Value <= alert.Value {
			writeError(w, http.StatusBadRequest, "Ya está por debajo de ese valor: elegí uno menor al actual")
			return
		}
	}
	if available {
		alert.BaseValue = reading.Value
	}
	created, err := a.store.CreateAlert(ctx, alert)
	if errors.Is(err, storage.ErrTooManyAlerts) {
		writeError(w, http.StatusConflict, "Llegaste al máximo de "+strconv.Itoa(storage.MaxAlertsPerUser)+" alertas: borrá alguna para crear otra")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo guardar la alerta")
		return
	}
	writeJSON(w, http.StatusCreated, alertView{Alert: created, Current: reading, Available: available, Path: alerts.TargetPath(created.TargetKind, created.Target)})
}

func alertID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// updateAlert pausa o reactiva una alerta. Al reactivarla, «cambia %» cuenta
// desde el valor de ese momento.
func (a *API) updateAlert(w http.ResponseWriter, r *http.Request) {
	id, ok := alertID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Alerta no válida")
		return
	}
	var body struct {
		Active bool `json:"active"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	alert, err := a.store.AlertByID(ctx, user, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No existe esa alerta")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer la alerta")
		return
	}
	base := 0.0
	if body.Active {
		if reading, available, err := a.alerts.Read(ctx, alert.TargetKind, alert.Target, alert.Source); err == nil && available {
			base = reading.Value
		}
	}
	if err := a.store.SetAlertActive(ctx, user, id, body.Active, base); err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo guardar la alerta")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) deleteAlert(w http.ResponseWriter, r *http.Request) {
	id, ok := alertID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Alerta no válida")
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	err := a.store.DeleteAlert(ctx, user, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No existe esa alerta")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo borrar la alerta")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) alertEvents(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	events, err := a.store.AlertEvents(ctx, user, queryInt(r, "limit", 30, 1, 100))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el historial de avisos")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": events})
}

// testAlert manda un aviso de prueba por los canales activos de la cuenta.
func (a *API) testAlert(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	results := a.alerts.SendTest(ctx, user)
	if len(results) == 0 {
		writeError(w, http.StatusBadRequest, "Primero activá las notificaciones o vinculá Telegram")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

type pushSubscriptionBody struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	ExpirationTime any `json:"expirationTime"`
}

// subscribePush guarda la suscripción de Web Push de este navegador.
func (a *API) subscribePush(w http.ResponseWriter, r *http.Request) {
	if !a.alerts.PushEnabled() {
		writeError(w, http.StatusNotFound, "Las notificaciones web no están habilitadas")
		return
	}
	var body pushSubscriptionBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	if !a.alerts.Push().ValidEndpoint(body.Endpoint) {
		writeError(w, http.StatusBadRequest, "Este navegador usa un servicio de notificaciones que no admitimos")
		return
	}
	if len(body.Keys.P256dh) < 80 || len(body.Keys.P256dh) > 100 || len(body.Keys.Auth) < 16 || len(body.Keys.Auth) > 40 {
		writeError(w, http.StatusBadRequest, "La suscripción del navegador está incompleta")
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	if err := a.store.SavePushSubscription(ctx, storage.PushSubscription{
		UserKey: user, Endpoint: body.Endpoint, P256dh: body.Keys.P256dh, Auth: body.Keys.Auth,
	}, r.UserAgent()); err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo guardar la suscripción")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) unsubscribePush(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := decodeJSON(w, r, &body); err != nil || body.Endpoint == "" {
		writeError(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	if err := a.store.DeletePushSubscription(ctx, user, body.Endpoint); err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo borrar la suscripción")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// linkTelegram devuelve un enlace de un solo uso que abre el bot con el código.
func (a *API) linkTelegram(w http.ResponseWriter, r *http.Request) {
	if !a.alerts.TelegramEnabled() {
		writeError(w, http.StatusNotFound, "Telegram no está habilitado")
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	link, expires, err := a.alerts.LinkTelegram(ctx, user)
	if err != nil {
		slog.Warn("no se pudo crear el enlace de Telegram", "error", err)
		writeError(w, http.StatusBadGateway, "Telegram no respondió; probá de nuevo en unos minutos")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": link, "expires_at": expires.Format(time.RFC3339)})
}

func (a *API) unlinkTelegram(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	if err := a.store.DeleteTelegramLink(ctx, user); err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo desvincular Telegram")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
