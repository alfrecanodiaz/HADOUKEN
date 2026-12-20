// Package e2e prueba las alertas de punta a punta, todo por HTTP de verdad:
// la API de Hadouken (httpapi), la base, el motor de alertas con el worker de
// Telegram corriendo y los dos servicios externos simulados según su
// documentación oficial (notifytest). Lo único que no corre es el syncer: la
// prueba guarda el precio y llama a Evaluate, que es lo que hace el syncer
// después de cada sincronización.
package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agente-hadoken/backend/internal/alerts"
	"agente-hadoken/backend/internal/httpapi"
	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/notify/notifytest"
	"agente-hadoken/backend/internal/security"
	"agente-hadoken/backend/internal/storage"
)

const (
	botToken  = "4242:token-de-prueba"
	botName   = "hadouken_e2e_bot"
	publicURL = "https://hadouken.example"
	chatID    = 987654
)

type browser struct {
	t      *testing.T
	base   string
	client *http.Client
}

func (b *browser) call(method, path string, body any) (int, map[string]any) {
	b.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = strings.NewReader(string(raw))
	}
	req, _ := http.NewRequest(method, b.base+path, reader)
	req.Header.Set("Content-Type", "application/json")
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	decoded := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&decoded)
	return res.StatusCode, decoded
}

// eventually repite check hasta que dé true o pasen 5 s (como la UI, que
// consulta cada 4 s mientras espera la vinculación).
func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("no pasó: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAlertsEndToEnd(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Servicios externos simulados, cada uno en su propio servidor HTTP.
	pushService := notifytest.NewPush()
	pushServer := httptest.NewServer(pushService)
	defer pushServer.Close()
	bot := notifytest.NewTelegram(botToken, botName)
	botServer := httptest.NewServer(bot)
	defer botServer.Close()

	// Hadouken: base, motor con los dos canales y API.
	store, err := storage.Open(filepath.Join(t.TempDir(), "market.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	auth, err := security.New("admin", "clave-de-prueba-larga", false, store)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, _ := notify.GenerateVAPID()
	vapid, err := notify.ParseVAPID(pub, priv, "mailto:alertas@example.com")
	if err != nil {
		t.Fatal(err)
	}
	push := notify.NewWebPush(vapid, []string{strings.TrimPrefix(pushServer.URL, "http://")})
	engine := alerts.New(store, push, notify.NewTelegram(botServer.URL, botToken), publicURL, nil)
	app := httptest.NewServer(httpapi.New(store, auth, nil, false, engine))
	defer app.Close()

	// El worker de Telegram, como en producción: long polling hasta cerrar.
	var worker sync.WaitGroup
	worker.Add(1)
	go func() { defer worker.Done(); engine.RunTelegram(ctx) }()
	defer func() { cancel(); worker.Wait() }()

	setPrice := func(price float64) {
		t.Helper()
		if err := store.SaveAssets(ctx, []storage.Asset{{ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Rank: 1, Price: price}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		engine.Evaluate(ctx, storage.AlertAsset) // lo que hace el syncer tras cada sincronización
	}
	setPrice(95000)

	jar, _ := cookiejar.New(nil)
	b := &browser{t: t, base: app.URL, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
	if code, _ := b.call(http.MethodPost, "/api/v1/login", map[string]string{"username": "admin", "password": "clave-de-prueba-larga"}); code != http.StatusOK {
		t.Fatalf("login = %d", code)
	}
	_, config := b.call(http.MethodGet, "/api/v1/config", nil)
	if channels := config["alerts"].(map[string]any); channels["push"] != true || channels["telegram"] != true {
		t.Fatalf("config = %+v", config)
	}

	// 1. Activar las notificaciones: el navegador se suscribe con la clave pública del servidor.
	_, list := b.call(http.MethodGet, "/api/v1/alerts", nil)
	publicKey := list["channels"].(map[string]any)["push"].(map[string]any)["public_key"].(string)
	pushService.BindServerKey(publicKey)
	sub := pushService.Subscription(pushServer.URL)
	if code, _ := b.call(http.MethodPost, "/api/v1/push/subscriptions", map[string]any{
		"endpoint": sub.Endpoint, "expirationTime": nil, "keys": map[string]string{"p256dh": sub.P256dh, "auth": sub.Auth},
	}); code != http.StatusNoContent {
		t.Fatalf("suscribir = %d", code)
	}

	// 2. Vincular Telegram: la app da el enlace t.me, la persona toca «Iniciar».
	_, link := b.call(http.MethodPost, "/api/v1/telegram/link", nil)
	start, ok := strings.CutPrefix(link["url"].(string), "https://t.me/"+botName+"?start=")
	if !ok {
		t.Fatalf("enlace = %+v", link)
	}
	bot.UserSays(chatID, "ana_py", "/start "+start)
	telegramLinked := func() bool {
		_, list := b.call(http.MethodGet, "/api/v1/alerts", nil)
		return list["channels"].(map[string]any)["telegram"].(map[string]any)["linked"] == true
	}
	eventually(t, "Telegram vinculado", telegramLinked)
	if sent := bot.Sent(); len(sent) != 1 || !strings.HasPrefix(sent[0].Plain, "Listo, tus alertas") {
		t.Fatalf("respuesta del bot = %+v", sent)
	}

	// 3. Crear la alerta y ver que no avisa antes de tiempo.
	code, created := b.call(http.MethodPost, "/api/v1/alerts", map[string]any{
		"target_kind": "asset", "target": "bitcoin", "condition": "above", "value": 100000, "channels": []string{"push", "telegram"},
	})
	if code != http.StatusCreated {
		t.Fatalf("crear = %d %+v", code, created)
	}
	alertID := strconv.Itoa(int(created["id"].(float64)))
	setPrice(99000)
	if len(pushService.Received()) != 0 || len(bot.Sent()) != 1 {
		t.Fatal("debajo del umbral no avisa")
	}

	// 4. El precio cruza: llega por los dos canales, con el mismo texto.
	setPrice(100250)
	got := pushService.Received()
	if len(got) != 1 {
		t.Fatalf("push = %+v (rechazos %v)", got, pushService.Errors())
	}
	if m := got[0]; m.Message.Title != "Bitcoin superó $100.000,00" || m.Message.URL != "/moneda/bitcoin" || m.Topic != "alerta-"+alertID ||
		m.Urgency != "high" || m.TTL != "3600" || !strings.HasSuffix(m.Message.Body, notify.Disclaimer) {
		t.Fatalf("push recibido = %+v", m)
	}
	sent := bot.Sent()
	last := sent[len(sent)-1]
	if last.ChatID != chatID || last.ParseMode != "HTML" || !strings.HasPrefix(last.Plain, got[0].Message.Title+"\nAhora $100.250,00\nFuente: CoinGecko") ||
		!strings.Contains(last.Text, `<a href="`+publicURL+`/moneda/bitcoin">`) {
		t.Fatalf("Telegram recibido = %+v", last)
	}
	_, events := b.call(http.MethodGet, "/api/v1/alerts/events", nil)
	items := events["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("historial = %+v", events)
	}
	for _, item := range items {
		e := item.(map[string]any)
		if e["delivered_at"] == nil || e["error"] != "" && e["error"] != nil || e["title"] != "Bitcoin superó $100.000,00" {
			t.Fatalf("aviso registrado = %+v", e)
		}
	}

	// 5. Los dos servicios piden esperar (429): el despachador reintenta y entrega igual.
	if code, _ := b.call(http.MethodPost, "/api/v1/alerts", map[string]any{
		"target_kind": "asset", "target": "bitcoin", "condition": "below", "value": 99500, "channels": []string{"push", "telegram"},
	}); code != http.StatusCreated {
		t.Fatalf("crear segunda alerta = %d", code)
	}
	pushService.Throttle(1)
	bot.Throttle(1)
	setPrice(99000)
	if len(pushService.Received()) != 2 || !strings.HasPrefix(bot.Sent()[len(bot.Sent())-1].Plain, "Bitcoin bajó de $99.500,00") {
		t.Fatalf("con 429 debía reintentar: push %d, telegram %+v", len(pushService.Received()), bot.Sent())
	}

	// 6. /stop desde Telegram desvincula; el aviso de prueba va solo al navegador.
	bot.UserSays(chatID, "ana_py", "/stop")
	eventually(t, "Telegram desvinculado", func() bool { return !telegramLinked() })
	_, test := b.call(http.MethodPost, "/api/v1/alerts/test", nil)
	if results := test["results"].(map[string]any); len(results) != 1 || results["push"] != "" {
		t.Fatalf("prueba = %+v", test)
	}

	// 7. El navegador anuló la suscripción (410): se borra sola.
	pushService.Gone()
	b.call(http.MethodPost, "/api/v1/alerts/test", nil)
	_, list = b.call(http.MethodGet, "/api/v1/alerts", nil)
	if subs := list["channels"].(map[string]any)["push"].(map[string]any)["subscriptions"]; subs != 0.0 {
		t.Fatalf("la suscripción vencida debía borrarse: %v", subs)
	}
	if errs := pushService.Errors(); len(errs) != 0 {
		t.Fatalf("el servicio de push rechazó envíos: %v", errs)
	}
}
