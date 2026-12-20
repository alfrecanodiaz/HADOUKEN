package notify_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"

	"agente-hadoken/backend/internal/notify"
)

func init() {
	// Las variables pueden venir del entorno o del .env de la raíz (como el servidor).
	_ = godotenv.Load("../../../.env")
}

// Pruebas contra los servicios reales. Se saltean si faltan las variables
// (placeholders documentados en .env.example y en el README, sección
// «Pruebas con los servicios reales»). Nunca corren en CI sin esas claves.

// requireEnv devuelve las variables pedidas o saltea la prueba nombrando las que faltan.
func requireEnv(t *testing.T, names ...string) map[string]string {
	t.Helper()
	values := map[string]string{}
	var missing []string
	for _, name := range names {
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			missing = append(missing, name)
		}
		values[name] = value
	}
	if len(missing) > 0 {
		t.Skipf("prueba con el servicio real: faltan %s", strings.Join(missing, ", "))
	}
	return values
}

// TestLiveWebPush manda un aviso de verdad a un navegador. La suscripción sale
// de la consola del navegador con la app abierta y las notificaciones activas:
// JSON.stringify((await (await navigator.serviceWorker.ready).pushManager.getSubscription()).toJSON())
// y tiene que haberse creado con la misma VAPID_PUBLIC_KEY.
func TestLiveWebPush(t *testing.T) {
	env := requireEnv(t, "E2E_WEBPUSH_SUBSCRIPTION", "VAPID_PUBLIC_KEY", "VAPID_PRIVATE_KEY", "VAPID_SUBJECT")
	var sub struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := json.Unmarshal([]byte(env["E2E_WEBPUSH_SUBSCRIPTION"]), &sub); err != nil || sub.Endpoint == "" {
		t.Fatalf("E2E_WEBPUSH_SUBSCRIPTION no es el JSON de PushSubscription.toJSON(): %v", err)
	}
	vapid, err := notify.ParseVAPID(env["VAPID_PUBLIC_KEY"], env["VAPID_PRIVATE_KEY"], env["VAPID_SUBJECT"])
	if err != nil {
		t.Fatal(err)
	}
	push := notify.NewWebPush(vapid, nil)
	if !push.ValidEndpoint(sub.Endpoint) {
		t.Fatal("el endpoint no es de un servicio de push conocido")
	}
	payload, err := notify.PushPayload(notify.Notice{
		Title: "Prueba real de Hadouken", Detail: "Si ves esta notificación, Web Push funciona",
		Source: "prueba E2E", Path: "/alertas", Tag: "alerta-prueba-e2e",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = notify.Retry(ctx, func() error {
		return push.Send(ctx, notify.Subscription{Endpoint: sub.Endpoint, P256dh: sub.Keys.P256dh, Auth: sub.Keys.Auth}, payload)
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	t.Log("aviso aceptado por el servicio de push: revisá que la notificación aparezca en el navegador")
}

// TestLiveTelegram manda un aviso de verdad con el bot. E2E_TELEGRAM_CHAT_ID es
// el id del chat privado de quien prueba: escribile cualquier cosa al bot y
// buscá message.chat.id en https://api.telegram.org/bot<TOKEN>/getUpdates
// (con el servidor de Hadouken apagado: Telegram admite un solo lector).
func TestLiveTelegram(t *testing.T) {
	env := requireEnv(t, "TELEGRAM_BOT_TOKEN", "E2E_TELEGRAM_CHAT_ID")
	chatID, err := strconv.ParseInt(env["E2E_TELEGRAM_CHAT_ID"], 10, 64)
	if err != nil {
		t.Fatal("E2E_TELEGRAM_CHAT_ID no es un número")
	}
	base := strings.TrimSpace(os.Getenv("TELEGRAM_API_BASE"))
	if base == "" {
		base = "https://api.telegram.org"
	}
	bot := notify.NewTelegram(base, env["TELEGRAM_BOT_TOKEN"])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	name, err := bot.BotUsername(ctx)
	if err != nil {
		t.Fatalf("getMe: %v", err)
	}
	text, err := notify.TelegramHTML(notify.Notice{
		Title: "Prueba real de Hadouken", Detail: "Si ves este mensaje, el bot @" + name + " funciona",
		Source: "prueba E2E", Path: "/alertas",
	}, os.Getenv("PUBLIC_BASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if err := notify.Retry(ctx, func() error { return bot.SendMessage(ctx, chatID, text, notify.ParseModeHTML) }); err != nil {
		t.Fatalf("sendMessage: %v", err)
	}
	t.Logf("mensaje enviado por @%s: revisá el chat", name)
}
