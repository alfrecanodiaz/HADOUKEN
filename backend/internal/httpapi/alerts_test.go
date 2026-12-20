package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agente-hadoken/backend/internal/alerts"
	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/notify/notifytest"
	"agente-hadoken/backend/internal/security"
	"agente-hadoken/backend/internal/storage"
)

type apiClient struct {
	t       *testing.T
	handler http.Handler
	cookie  string
}

func (c *apiClient) do(method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	c.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	if setCookie := rec.Header().Get("Set-Cookie"); setCookie != "" {
		c.cookie = strings.Split(setCookie, ";")[0]
	}
	decoded := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &decoded)
	return rec, decoded
}

func newAlertsAPI(t *testing.T, withChannels bool) (*apiClient, *storage.Store, *notifytest.Push, string) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "market.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	auth, err := security.New("admin", "clave-de-prueba-larga", false, store)
	if err != nil {
		t.Fatal(err)
	}
	pushService := notifytest.NewPush()
	pushServer := httptest.NewServer(pushService)
	t.Cleanup(pushServer.Close)
	bot := httptest.NewServer(notifytest.NewTelegram("1:abc", "hadouken_bot"))
	t.Cleanup(bot.Close)
	engine := alerts.New(store, nil, nil, "", nil)
	if withChannels {
		pub, priv, _ := notify.GenerateVAPID()
		vapid, _ := notify.ParseVAPID(pub, priv, "mailto:a@example.com")
		engine = alerts.New(store, notify.NewWebPush(vapid, []string{strings.TrimPrefix(pushServer.URL, "http://")}), notify.NewTelegram(bot.URL, "1:abc"), "", nil)
	}
	client := &apiClient{t: t, handler: New(store, auth, nil, false, engine)}
	if rec, _ := client.do(http.MethodPost, "/api/v1/login", map[string]string{"username": "admin", "password": "clave-de-prueba-larga"}); rec.Code != http.StatusOK {
		t.Fatalf("login = %d", rec.Code)
	}
	if err := store.SaveAssets(context.Background(), []storage.Asset{{ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Rank: 1, Price: 95000}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return client, store, pushService, pushServer.URL
}

func TestAlertsHiddenWithoutChannels(t *testing.T) {
	client, _, _, _ := newAlertsAPI(t, false)
	_, config := client.do(http.MethodGet, "/api/v1/config", nil)
	if channels := config["alerts"].(map[string]any); channels["push"] != false || channels["telegram"] != false {
		t.Fatalf("config = %+v", config)
	}
	if rec, _ := client.do(http.MethodGet, "/api/v1/alerts", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("sin canales /alerts = %d, quería 404", rec.Code)
	}
}

func TestAlertsAPI(t *testing.T) {
	client, store, pushService, pushURL := newAlertsAPI(t, true)
	_, config := client.do(http.MethodGet, "/api/v1/config", nil)
	if channels := config["alerts"].(map[string]any); channels["push"] != true || channels["telegram"] != true {
		t.Fatalf("config = %+v", config)
	}
	anonymous := &apiClient{t: t, handler: client.handler}
	if rec, _ := anonymous.do(http.MethodGet, "/api/v1/alerts", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sin sesión = %d", rec.Code)
	}

	bad := []map[string]any{
		{"target_kind": "asset", "target": "bitcoin", "condition": "above", "value": 90000, "channels": []string{"push"}},    // ya está arriba
		{"target_kind": "asset", "target": "bitcoin", "condition": "below", "value": 96000, "channels": []string{"push"}},    // ya está abajo
		{"target_kind": "asset", "target": "bitcoin", "condition": "change_pct", "value": 150, "channels": []string{"push"}}, // % fuera de rango
		{"target_kind": "asset", "target": "bitcoin", "condition": "above", "value": 100000, "channels": []string{}},         // sin canal
		{"target_kind": "asset", "target": "bitcoin", "condition": "above", "value": 100000, "channels": []string{"email"}},  // canal inexistente
		{"target_kind": "asset", "target": "no-existe", "condition": "above", "value": 1, "channels": []string{"push"}},      // activo inexistente
		{"target_kind": "currency", "target": "USDT", "source": "BCP", "condition": "above", "value": 1, "channels": []string{"push"}},
		{"target_kind": "currency", "target": "USD", "source": "otra", "condition": "above", "value": 1, "channels": []string{"push"}},
		{"target_kind": "asset", "target": "bitcoin", "condition": "above", "value": -1, "channels": []string{"push"}},
	}
	for i, body := range bad {
		if rec, _ := client.do(http.MethodPost, "/api/v1/alerts", body); rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("caso %d: estado %d, quería un 4xx", i, rec.Code)
		}
	}

	rec, created := client.do(http.MethodPost, "/api/v1/alerts", map[string]any{
		"target_kind": "asset", "target": "bitcoin", "condition": "above", "value": 100000, "channels": []string{"push", "push", "telegram"},
	})
	if rec.Code != http.StatusCreated || created["base_value"] != 95000.0 || len(created["channels"].([]any)) != 2 || created["path"] != "/moneda/bitcoin" {
		t.Fatalf("crear = %d %+v", rec.Code, created)
	}
	if rec, _ := client.do(http.MethodPost, "/api/v1/alerts", map[string]any{
		"target_kind": "currency", "target": "usd", "source": "sell", "condition": "change_pct", "value": 1.5, "channels": []string{"telegram"},
	}); rec.Code != http.StatusCreated {
		t.Fatalf("alerta de casas sin datos todavía = %d", rec.Code)
	}
	_, list := client.do(http.MethodGet, "/api/v1/alerts", nil)
	items := list["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("lista = %+v", list)
	}
	btc := items[1].(map[string]any)
	if current := btc["current"].(map[string]any); current["name"] != "Bitcoin" || current["value"] != 95000.0 || btc["available"] != true {
		t.Fatalf("alerta con valor actual = %+v", btc)
	}
	if usd := items[0].(map[string]any); usd["available"] != false || usd["target"] != "USD" {
		t.Fatalf("alerta sin pizarra = %+v", usd)
	}
	channels := list["channels"].(map[string]any)
	if push := channels["push"].(map[string]any); push["enabled"] != true || push["public_key"] == "" || push["subscriptions"] != 0.0 {
		t.Fatalf("canales = %+v", channels)
	}

	id := int64(created["id"].(float64))
	idPath := "/api/v1/alerts/" + jsonInt(id)
	if rec, _ := client.do(http.MethodPatch, idPath, map[string]bool{"active": false}); rec.Code != http.StatusNoContent {
		t.Fatalf("pausar = %d", rec.Code)
	}
	if got, _ := store.AlertByID(context.Background(), "admin", id); got.Active {
		t.Fatal("la alerta debía quedar pausada")
	}
	if rec, _ := client.do(http.MethodPatch, "/api/v1/alerts/999", map[string]bool{"active": true}); rec.Code != http.StatusNotFound {
		t.Fatalf("pausar inexistente = %d", rec.Code)
	}

	// Suscripción de Web Push: solo servicios conocidos.
	if rec, _ := client.do(http.MethodPost, "/api/v1/push/subscriptions", map[string]any{
		"endpoint": "https://evil.example.com/x", "keys": map[string]string{"p256dh": strings.Repeat("A", 87), "auth": strings.Repeat("A", 22)},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("endpoint no permitido = %d", rec.Code)
	}
	sub := pushService.Subscription(pushURL)
	if rec, body := client.do(http.MethodPost, "/api/v1/push/subscriptions", map[string]any{
		"endpoint": sub.Endpoint, "expirationTime": nil, "keys": map[string]string{"p256dh": sub.P256dh, "auth": sub.Auth},
	}); rec.Code != http.StatusNoContent {
		t.Fatalf("suscribir = %d %+v", rec.Code, body)
	}
	rec, test := client.do(http.MethodPost, "/api/v1/alerts/test", nil)
	if rec.Code != http.StatusOK || len(pushService.Received()) != 1 || pushService.Received()[0].Message.Title != "Aviso de prueba de Hadouken" {
		t.Fatalf("prueba = %d %+v %+v", rec.Code, test, pushService.Errors())
	}

	rec, link := client.do(http.MethodPost, "/api/v1/telegram/link", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(link["url"].(string), "https://t.me/hadouken_bot?start=") {
		t.Fatalf("vincular Telegram = %d %+v", rec.Code, link)
	}
	if rec, _ := client.do(http.MethodDelete, "/api/v1/telegram/link", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("desvincular = %d", rec.Code)
	}
	if rec, _ := client.do(http.MethodGet, "/api/v1/alerts/events", nil); rec.Code != http.StatusOK {
		t.Fatalf("historial = %d", rec.Code)
	}
	if rec, _ := client.do(http.MethodDelete, "/api/v1/push/subscriptions", map[string]string{"endpoint": sub.Endpoint}); rec.Code != http.StatusNoContent {
		t.Fatalf("desuscribir = %d", rec.Code)
	}
	if rec, _ := client.do(http.MethodDelete, idPath, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("borrar = %d", rec.Code)
	}
	if rec, _ := client.do(http.MethodDelete, idPath, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("borrar dos veces = %d", rec.Code)
	}
}

func jsonInt(id int64) string {
	raw, _ := json.Marshal(id)
	return string(raw)
}
