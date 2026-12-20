package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"agente-hadoken/backend/internal/alerts"
	"agente-hadoken/backend/internal/market"
	"agente-hadoken/backend/internal/security"
	"agente-hadoken/backend/internal/storage"
)

type API struct {
	store       *storage.Store
	auth        *security.Auth
	syncer      *market.Syncer
	allowSignup bool
	alerts      *alerts.Engine
}

var sortOptions = map[string]bool{"": true, "gainers": true, "losers": true, "volume": true}

func New(store *storage.Store, auth *security.Auth, syncer *market.Syncer, allowSignup bool, engine *alerts.Engine) http.Handler {
	api := &API{store: store, auth: auth, syncer: syncer, allowSignup: allowSignup, alerts: engine}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", api.health)
	mux.HandleFunc("POST /api/v1/login", api.login)
	mux.HandleFunc("GET /api/v1/session", api.session)
	mux.HandleFunc("POST /api/v1/logout", api.logout)
	mux.HandleFunc("GET /api/v1/config", api.publicConfig)
	mux.HandleFunc("POST /api/v1/register", api.register)
	mux.Handle("GET /api/v1/favorites", api.requireAuth(http.HandlerFunc(api.favorites)))
	mux.Handle("PUT /api/v1/favorites/{id}", api.requireAuth(http.HandlerFunc(api.addFavorite)))
	mux.Handle("DELETE /api/v1/favorites/{id}", api.requireAuth(http.HandlerFunc(api.removeFavorite)))
	mux.Handle("GET /api/v1/dashboard", api.requireAuth(http.HandlerFunc(api.dashboard)))
	mux.Handle("GET /api/v1/assets", api.requireAuth(http.HandlerFunc(api.assets)))
	mux.Handle("GET /api/v1/assets/{id}", api.requireAuth(http.HandlerFunc(api.asset)))
	mux.Handle("GET /api/v1/assets/{id}/history", api.requireAuth(http.HandlerFunc(api.history)))
	mux.Handle("GET /api/v1/fx", api.requireAuth(http.HandlerFunc(api.fx)))
	mux.Handle("GET /api/v1/fx/{currency}/history", api.requireAuth(http.HandlerFunc(api.fxHistory)))
	mux.Handle("GET /api/v1/exchanges", api.requireAuth(http.HandlerFunc(api.exchanges)))
	mux.Handle("GET /api/v1/portfolio", api.requireAuth(http.HandlerFunc(api.portfolio)))
	mux.Handle("GET /api/v1/portfolio/history", api.requireAuth(http.HandlerFunc(api.portfolioHistory)))
	mux.Handle("POST /api/v1/portfolio/transactions", api.requireAuth(http.HandlerFunc(api.addPortfolioTx)))
	mux.Handle("DELETE /api/v1/portfolio/transactions/{id}", api.requireAuth(http.HandlerFunc(api.deletePortfolioTx)))
	mux.Handle("GET /api/v1/alerts", api.requireAlerts(api.listAlerts))
	mux.Handle("POST /api/v1/alerts", api.requireAlerts(api.createAlert))
	mux.Handle("GET /api/v1/alerts/events", api.requireAlerts(api.alertEvents))
	mux.Handle("POST /api/v1/alerts/test", api.requireAlerts(api.testAlert))
	mux.Handle("PATCH /api/v1/alerts/{id}", api.requireAlerts(api.updateAlert))
	mux.Handle("DELETE /api/v1/alerts/{id}", api.requireAlerts(api.deleteAlert))
	mux.Handle("POST /api/v1/push/subscriptions", api.requireAlerts(api.subscribePush))
	mux.Handle("DELETE /api/v1/push/subscriptions", api.requireAlerts(api.unsubscribePush))
	mux.Handle("POST /api/v1/telegram/link", api.requireAlerts(api.linkTelegram))
	mux.Handle("DELETE /api/v1/telegram/link", api.requireAlerts(api.unlinkTelegram))
	mux.Handle("GET /api/v1/events", api.requireAuth(http.HandlerFunc(api.events)))
	// Cualquier otra ruta /api/ responde 404 en JSON: no cae en el index del SPA.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "No existe ese recurso")
	})
	mux.Handle("/", spaHandler(os.DirFS("static")))
	return requestLog(securityHeaders(mux))
}

// health responde a Render: 200 si la base contesta, 503 si no. Incluye el
// motor y el rol de los workers de esta instancia (líder o en espera).
func (a *API) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	body := map[string]string{
		"status":   "ok",
		"database": string(a.store.Dialect()),
		"workers":  a.syncer.Status().WorkerRole,
	}
	if err := a.store.Ping(ctx); err != nil {
		slog.Error("health: la base no responde", "error", err)
		body["status"] = "degraded"
		writeJSON(w, http.StatusServiceUnavailable, body)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		User     string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	err := a.auth.Login(w, r, body.User, body.Password)
	if err != nil {
		ctx, cancel := contextWithTimeout(r)
		defer cancel()
		level, eventType := "warning", "login_failed"
		status := http.StatusUnauthorized
		message := "Intento de inicio de sesión rechazado"
		if errors.Is(err, security.ErrRateLimited) {
			status = http.StatusTooManyRequests
			eventType = "login_rate_limited"
			message = "Se superó el límite de intentos de inicio de sesión"
		}
		_ = a.store.Log(ctx, level, eventType, message)
		writeError(w, status, message)
		return
	}
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	_ = a.store.Log(ctx, "info", "login_success", "Inicio de sesión correcto")
	user := strings.ToLower(strings.TrimSpace(body.User))
	if a.auth.IsAdmin(body.User) {
		user = body.User
	}
	writeJSON(w, http.StatusOK, a.sessionBody(user))
}

func (a *API) sessionBody(user string) map[string]any {
	return map[string]any{"username": user, "is_admin": a.auth.IsAdmin(user)}
}

func (a *API) publicConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"signup_enabled": a.allowSignup,
		// Canales de alertas configurados; sin ninguno la interfaz oculta las alertas.
		"alerts": map[string]bool{"push": a.alerts.PushEnabled(), "telegram": a.alerts.TelegramEnabled()},
	})
}

func (a *API) register(w http.ResponseWriter, r *http.Request) {
	if !a.allowSignup {
		writeError(w, http.StatusForbidden, "El registro de cuentas no está habilitado")
		return
	}
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	err := a.auth.Register(w, r, body.Email, body.Password)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	switch {
	case err == nil:
		_ = a.store.Log(ctx, "info", "signup", "Se creó una cuenta nueva")
		writeJSON(w, http.StatusCreated, a.sessionBody(strings.ToLower(strings.TrimSpace(body.Email))))
	case errors.Is(err, security.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, "Demasiados intentos; probá de nuevo en un minuto")
	case errors.Is(err, security.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "Revisá el correo: no parece válido")
	case errors.Is(err, security.ErrWeakPassword):
		writeError(w, http.StatusBadRequest, "La contraseña debe tener entre 10 y 72 caracteres")
	case errors.Is(err, storage.ErrEmailTaken):
		writeError(w, http.StatusConflict, "Ya existe una cuenta con ese correo")
	default:
		writeError(w, http.StatusInternalServerError, "No se pudo crear la cuenta")
	}
}

func (a *API) favorites(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	ids, err := a.store.FavoriteIDs(ctx, user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer tus favoritos")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ids})
}

func (a *API) addFavorite(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	err := a.store.AddFavorite(ctx, user, r.PathValue("id"))
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No existe ese activo")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo guardar el favorito")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) removeFavorite(w http.ResponseWriter, r *http.Request) {
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	if err := a.store.RemoveFavorite(ctx, user, r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo quitar el favorito")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) session(w http.ResponseWriter, r *http.Request) {
	user, ok := a.auth.User(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "No hay una sesión activa")
		return
	}
	writeJSON(w, http.StatusOK, a.sessionBody(user))
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	a.auth.Logout(w, r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	_ = a.store.Log(ctx, "info", "logout", "Cierre de sesión")
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	summary, err := a.store.Summary(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el resumen")
		return
	}
	rates, err := a.store.FX(ctx, storage.ProviderECB)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer los tipos de cambio")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"summary": summary,
		"fx":      rates,
		"sync":    a.syncer.Status(),
	})
}

func (a *API) assets(w http.ResponseWriter, r *http.Request) {
	page := queryInt(r, "page", 1, 1, 1000000)
	pageSize := queryInt(r, "page_size", 50, 1, 100)
	search := strings.TrimSpace(r.URL.Query().Get("search"))
	if len(search) > 80 {
		writeError(w, http.StatusBadRequest, "Búsqueda demasiado larga")
		return
	}
	sort := r.URL.Query().Get("sort")
	if !sortOptions[sort] {
		writeError(w, http.StatusBadRequest, "Orden no válido")
		return
	}
	user, _ := a.auth.User(r)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	assets, total, err := a.store.Assets(ctx, storage.AssetQuery{
		Search: search, Page: page, PageSize: pageSize, Sort: sort,
		UserKey: user, OnlyFavorites: r.URL.Query().Get("favorites") == "1",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer los activos")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": assets, "total": total, "page": page, "page_size": pageSize,
	})
}

// asset devuelve un activo por su id, para la ficha de cada moneda.
func (a *API) asset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || len(id) > 120 {
		writeError(w, http.StatusBadRequest, "Activo no válido")
		return
	}
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	asset, err := a.store.AssetByID(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No existe ese activo")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el activo")
		return
	}
	writeJSON(w, http.StatusOK, asset)
}

// maxHistoryPoints limita los puntos por respuesta: 90 días por hora son
// ~2200 puntos y el gráfico no necesita tantos.
const maxHistoryPoints = 400

// maxHistoryHours es el rango más largo de la ficha: un año (con margen).
const maxHistoryHours = 24 * 366

func (a *API) history(w http.ResponseWriter, r *http.Request) {
	hours := queryInt(r, "hours", 24, 1, maxHistoryHours)
	id := r.PathValue("id")
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	points, err := a.store.History(ctx, id, time.Now().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el historial")
		return
	}
	// Abrir la ficha adelanta la carga del historial largo de esa moneda.
	if err := a.store.RequestBackfill(ctx, id, time.Now()); err != nil {
		slog.Warn("no se pudo pedir el historial largo", "asset", id, "error", err)
	}
	backfill, source, err := a.store.BackfillStatus(ctx, id)
	if err != nil {
		backfill, source = "", ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":    thinByTime(points, maxHistoryPoints),
		"hours":    hours,
		"backfill": backfill,
		"source":   historySource(backfill, source),
	})
}

// historySource nombra de dónde sale la serie que ve la ficha.
func historySource(backfill, source string) string {
	if backfill != storage.BackfillDone {
		return "Hadouken"
	}
	switch source {
	case "coingecko":
		return "Hadouken y CoinGecko"
	case "binance":
		return "Hadouken y Binance"
	}
	return "Hadouken"
}

// thinByTime reduce una serie a lo sumo a max puntos repartidos en el tiempo:
// divide el período en max tramos iguales y deja el último punto de cada uno.
// Así un año con días, horas y minutos no le da más ancho del gráfico a las
// últimas 24 h solo porque tienen más puntos. Conserva siempre el primero.
func thinByTime(points []storage.PricePoint, max int) []storage.PricePoint {
	if len(points) <= max || max < 2 {
		return points
	}
	first, last := points[0].At, points[len(points)-1].At
	span := last.Sub(first)
	if span <= 0 {
		return thinPoints(points, max)
	}
	out := make([]storage.PricePoint, 0, max+1)
	out = append(out, points[0])
	bucket := -1
	for i := 1; i < len(points); i++ {
		current := int(float64(points[i].At.Sub(first)) / float64(span) * float64(max-1))
		if current == bucket {
			out[len(out)-1] = points[i]
			continue
		}
		bucket = current
		out = append(out, points[i])
	}
	return out
}

// thinPoints reduce una serie a lo sumo a max puntos tomando uno cada tantos,
// y conserva siempre el primero y el último (el precio más reciente).
func thinPoints[T any](points []T, max int) []T {
	if len(points) <= max || max < 2 {
		return points
	}
	out := make([]T, 0, max)
	step := float64(len(points)-1) / float64(max-1)
	for i := 0; i < max-1; i++ {
		out = append(out, points[int(float64(i)*step)])
	}
	return append(out, points[len(points)-1])
}

var fxProviders = map[string]string{
	storage.ProviderBCP: "Banco Central del Paraguay vía Frankfurter",
	storage.ProviderECB: "Banco Central Europeo vía Frankfurter",
}

// exchangeCurrencies son las monedas con pizarra de casas de cambio.
var exchangeCurrencies = map[string]bool{"USD": true, "BRL": true, "ARS": true, "EUR": true, "USDT": true}

func currencyParam(value string) (string, bool) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if len(value) < 3 || len(value) > 4 {
		return "", false
	}
	for _, r := range value {
		if r < 'A' || r > 'Z' {
			return "", false
		}
	}
	return value, true
}

// fx devuelve las últimas tasas de un proveedor (BCP por defecto: guaraníes
// por unidad de cada moneda) con la tasa del día anterior para la variación.
func (a *API) fx(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToUpper(r.URL.Query().Get("provider"))
	if provider == "" {
		provider = storage.ProviderBCP
	}
	source, ok := fxProviders[provider]
	if !ok {
		writeError(w, http.StatusBadRequest, "Proveedor no válido")
		return
	}
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	quotes, err := a.store.FXQuotes(ctx, provider)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer los tipos de cambio")
		return
	}
	rateDate := ""
	for _, quote := range quotes {
		if quote.RateDate > rateDate {
			rateDate = quote.RateDate
		}
	}
	status := a.syncer.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": provider, "source": source, "rate_date": rateDate, "items": quotes,
		"last_success": status.BCPLastSuccess, "error": status.BCPError,
	})
}

func (a *API) fxHistory(w http.ResponseWriter, r *http.Request) {
	currency, ok := currencyParam(r.PathValue("currency"))
	if !ok {
		writeError(w, http.StatusBadRequest, "Moneda no válida")
		return
	}
	days := queryInt(r, "days", 90, 7, 3650)
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	since := time.Now().AddDate(0, 0, -days).Format("2006-01-02")
	points, err := a.store.FXHistory(ctx, storage.ProviderBCP, currency, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el historial")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": storage.ProviderBCP, "source": fxProviders[storage.ProviderBCP],
		"currency": currency, "days": days, "items": points,
	})
}

// exchanges devuelve la pizarra de casas de cambio de una moneda: compra y
// venta por casa, mejor compra y mejor venta, hora y fuente de cada dato.
func (a *API) exchanges(w http.ResponseWriter, r *http.Request) {
	currency, ok := currencyParam(r.URL.Query().Get("currency"))
	if r.URL.Query().Get("currency") == "" {
		currency, ok = "USD", true
	}
	if !ok || !exchangeCurrencies[currency] {
		writeError(w, http.StatusBadRequest, "Moneda no válida")
		return
	}
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	quotes, err := a.store.LatestExchangeQuotes(ctx, currency)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudieron leer las casas de cambio")
		return
	}
	writeJSON(w, http.StatusOK, market.BuildBoard(currency, quotes, time.Now().UTC()))
}

func (a *API) events(w http.ResponseWriter, r *http.Request) {
	if user, _ := a.auth.User(r); !a.auth.IsAdmin(user) {
		writeError(w, http.StatusForbidden, "Solo la cuenta de administración ve el registro")
		return
	}
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	events, err := a.store.Events(ctx, queryInt(r, "limit", 50, 1, 200))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "No se pudo leer el registro")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": events})
}

func (a *API) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.auth.User(r); !ok {
			writeError(w, http.StatusUnauthorized, "La sesión expiró")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// spaHandler sirve el frontend compilado. Los archivos que existen se sirven
// tal cual; una ruta del SPA sin extensión (/moneda/bitcoin) recibe index.html
// para que el router de Angular la resuelva. Un archivo con extensión que no
// existe (un .js viejo) da 404 en vez de devolver HTML con otro tipo.
// index.html va sin caché: así cada deploy toma los nuevos bundles con hash.
func spaHandler(files fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(files, name); err == nil && !info.IsDir() {
				fileServer.ServeHTTP(w, r)
				return
			}
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
		}
		index, err := fs.ReadFile(files, "index.html")
		if err != nil {
			http.Error(w, "Frontend no compilado; ejecutá el build de Angular.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(index)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("se esperaba un único objeto JSON")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func queryInt(r *http.Request, key string, fallback, min, max int) int {
	value := r.URL.Query().Get(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < min {
		return fallback
	}
	if parsed > max {
		return max
	}
	return parsed
}

func contextWithTimeout(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 10*time.Second)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// requestLog deja una línea por pedido a la API (sin query string, que puede
// traer búsquedas) con estado y duración. Los estáticos y /healthz no se anotan.
func requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		level := slog.LevelInfo
		if recorder.status >= 500 {
			level = slog.LevelError
		}
		slog.Log(r.Context(), level, "http", "method", r.Method, "path", r.URL.Path,
			"status", recorder.status, "ms", time.Since(start).Milliseconds())
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https://assets.coingecko.com https://coin-images.coingecko.com data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; font-src 'self' https://fonts.gstatic.com; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}
