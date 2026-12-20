package notify_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/notify/notifytest"
)

func newPush(t *testing.T, extra ...string) *notify.WebPush {
	t.Helper()
	pub, priv, err := notify.GenerateVAPID()
	if err != nil {
		t.Fatal(err)
	}
	vapid, err := notify.ParseVAPID(pub, priv, "mailto:alertas@example.com")
	if err != nil {
		t.Fatalf("ParseVAPID() error = %v", err)
	}
	if vapid.PublicKey() != pub {
		t.Fatalf("PublicKey() = %q, quería %q", vapid.PublicKey(), pub)
	}
	return notify.NewWebPush(vapid, extra)
}

func TestParseVAPIDRejectsBadKeys(t *testing.T) {
	pub, priv, _ := notify.GenerateVAPID()
	otherPub, _, _ := notify.GenerateVAPID()
	cases := map[string][3]string{
		"pública inválida":    {"no-es-una-clave", priv, "mailto:a@b.c"},
		"privada inválida":    {pub, "corta", "mailto:a@b.c"},
		"par que no coincide": {otherPub, priv, "mailto:a@b.c"},
		"sujeto inválido":     {pub, priv, "a@b.c"},
	}
	for name, c := range cases {
		if _, err := notify.ParseVAPID(c[0], c[1], c[2]); err == nil {
			t.Errorf("%s: se esperaba un error", name)
		}
	}
}

func TestValidEndpoint(t *testing.T) {
	push := newPush(t, "127.0.0.1:9100")
	cases := map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":                true,
		"https://updates.push.services.mozilla.com/wpush/v2/abc": true,
		"https://web.push.apple.com/QOabc":                       true,
		"https://db5p.notify.windows.com/w/?token=abc":           true,
		"http://fcm.googleapis.com/fcm/send/abc":                 false,
		"https://fcm.googleapis.com:8443/fcm/send/abc":           false,
		"https://evil.example.com/push":                          false,
		"https://fcm.googleapis.com.evil.com/x":                  false,
		"https://169.254.169.254/latest/meta-data":               false,
		"https://user:pass@fcm.googleapis.com/x":                 false,
		"http://127.0.0.1:9100/push/simulado":                    true,
		"http://127.0.0.1:9101/push/simulado":                    false,
	}
	for endpoint, want := range cases {
		if got := push.ValidEndpoint(endpoint); got != want {
			t.Errorf("ValidEndpoint(%q) = %v, quería %v", endpoint, got, want)
		}
	}
}

func TestWebPushEncryptsAndSignsForSimulatedService(t *testing.T) {
	service := notifytest.NewPush()
	server := httptest.NewServer(service)
	defer server.Close()
	push := newPush(t, strings.TrimPrefix(server.URL, "http://"))
	message := notify.Message{Title: "Bitcoin superó $100.000,00", Body: "Ahora $100.120,00 · CoinGecko.", URL: "/moneda/bitcoin", Tag: "alerta-1"}
	if err := push.Send(context.Background(), service.Subscription(server.URL), message); err != nil {
		t.Fatalf("Send() error = %v (rechazos: %v)", err, service.Errors())
	}
	got := service.Received()
	if len(got) != 1 || got[0].Message != message || got[0].Subject != "mailto:alertas@example.com" || got[0].TTL != "3600" {
		t.Fatalf("recibido = %+v", got)
	}

	service.Gone()
	if err := push.Send(context.Background(), service.Subscription(server.URL), message); !errors.Is(err, notify.ErrSubscriptionGone) {
		t.Fatalf("con 410 se esperaba ErrSubscriptionGone, llegó %v", err)
	}
}

func TestWebPushRefusesUnknownService(t *testing.T) {
	push := newPush(t)
	err := push.Send(context.Background(), notify.Subscription{Endpoint: "http://127.0.0.1:1/x", P256dh: "a", Auth: "b"}, notify.Message{Title: "x"})
	if err == nil {
		t.Fatal("se esperaba un error con un servicio no permitido")
	}
}

func TestEncryptRejectsBadKeys(t *testing.T) {
	if _, err := notify.Encrypt(notify.Subscription{P256dh: "AAAA", Auth: "AAAAAAAAAAAAAAAAAAAAAA"}, []byte("hola")); err == nil {
		t.Fatal("se esperaba un error con una clave p256dh inválida")
	}
}

func TestTelegramClient(t *testing.T) {
	bot := notifytest.NewTelegram("123:secreto", "hadouken_alertas_bot")
	server := httptest.NewServer(bot)
	defer server.Close()
	ctx := context.Background()
	client := notify.NewTelegram(server.URL, "123:secreto")
	name, err := client.BotUsername(ctx)
	if err != nil || name != "hadouken_alertas_bot" {
		t.Fatalf("BotUsername() = %q, %v", name, err)
	}
	bot.UserSays(42, "ana", "/start abc")
	updates, err := client.Updates(ctx, 0, time.Second)
	if err != nil || len(updates) != 1 || updates[0].Message.Text != "/start abc" || updates[0].Message.Chat.ID != 42 {
		t.Fatalf("Updates() = %+v, %v", updates, err)
	}
	if updates, _ := client.Updates(ctx, updates[0].UpdateID+1, 0); len(updates) != 0 {
		t.Fatalf("con offset no debían volver mensajes: %+v", updates)
	}
	if err := client.SendMessage(ctx, 42, "hola"); err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
	if sent := bot.Sent(); len(sent) != 1 || sent[0].ChatID != 42 || sent[0].Text != "hola" {
		t.Fatalf("enviados = %+v", sent)
	}
	bot.Block(42)
	if err := client.SendMessage(ctx, 42, "hola"); !errors.Is(err, notify.ErrChatBlocked) {
		t.Fatalf("con el bot bloqueado se esperaba ErrChatBlocked, llegó %v", err)
	}
	// Con un token equivocado el error no repite el token (va en la URL).
	bad := notify.NewTelegram(server.URL, "999:otro-secreto")
	if _, err := bad.BotUsername(ctx); err == nil || strings.Contains(err.Error(), "otro-secreto") {
		t.Fatalf("error con token inválido = %v", err)
	}
	down := notify.NewTelegram("http://127.0.0.1:1", "999:otro-secreto")
	if _, err := down.BotUsername(ctx); err == nil || strings.Contains(err.Error(), "otro-secreto") {
		t.Fatalf("error sin conexión = %v", err)
	}
	if link := notify.StartLink("hadouken_alertas_bot", "a-b_c"); link != "https://t.me/hadouken_alertas_bot?start=a-b_c" {
		t.Fatalf("StartLink() = %q", link)
	}
}

// pushRequest arma un envío a mano para probar cada regla del simulador.
func pushRequest(t *testing.T, url string, headers map[string]string, body []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func TestPushSimulatorFollowsRFC8030(t *testing.T) {
	service := notifytest.NewPush()
	server := httptest.NewServer(service)
	defer server.Close()
	push := newPush(t, strings.TrimPrefix(server.URL, "http://"))
	service.BindServerKey(push.PublicKey())
	sub := service.Subscription(server.URL)

	// Un envío correcto: 201, Location, TTL, Urgency y Topic como manda la RFC.
	message, _ := notify.PushPayload(sampleNotice())
	if err := push.Send(context.Background(), sub, message); err != nil {
		t.Fatalf("Send() error = %v (rechazos %v)", err, service.Errors())
	}
	got := service.Received()[0]
	if got.TTL != "3600" || got.Urgency != "high" || got.Topic != "alerta-12" || got.Message != message {
		t.Fatalf("recibido = %+v", got)
	}

	// Reglas del simulador, con pedidos armados a mano.
	cases := []struct {
		name    string
		headers map[string]string
		body    []byte
		want    int
	}{
		{"sin TTL", map[string]string{"Content-Encoding": "aes128gcm"}, []byte("x"), http.StatusBadRequest},
		{"Urgency inválido", map[string]string{"TTL": "60", "Urgency": "urgente", "Content-Encoding": "aes128gcm"}, []byte("x"), http.StatusBadRequest},
		{"Topic largo", map[string]string{"TTL": "60", "Topic": strings.Repeat("a", 33), "Content-Encoding": "aes128gcm"}, []byte("x"), http.StatusBadRequest},
		{"otro cifrado", map[string]string{"TTL": "60", "Content-Encoding": "aesgcm"}, []byte("x"), http.StatusBadRequest},
		{"sin firma", map[string]string{"TTL": "60", "Content-Encoding": "aes128gcm"}, []byte("x"), http.StatusUnauthorized},
		{"firma falsa", map[string]string{"TTL": "60", "Content-Encoding": "aes128gcm", "Authorization": "vapid t=a.b.c, k=AAAA"}, []byte("x"), http.StatusForbidden},
	}
	for _, c := range cases {
		if res := pushRequest(t, sub.Endpoint, c.headers, c.body); res.StatusCode != c.want {
			t.Errorf("%s: HTTP %d, quería %d", c.name, res.StatusCode, c.want)
		}
	}

	// Firmado con otras claves VAPID (la suscripción se hizo con las primeras): 403.
	other := newPush(t, strings.TrimPrefix(server.URL, "http://"))
	if err := other.Send(context.Background(), sub, message); err == nil || !strings.Contains(err.Error(), "VAPID") {
		t.Fatalf("con otra clave se esperaba el rechazo de VAPID, llegó %v", err)
	}

	// 429 con Retry-After: el emisor lo informa y Retry reintenta una vez.
	service.Throttle(1)
	var retry *notify.RetryAfterError
	if err := push.Send(context.Background(), sub, message); !errors.As(err, &retry) || retry.After != time.Second {
		t.Fatalf("con 429 se esperaba RetryAfterError de 1 s, llegó %v", err)
	}
	service.Throttle(1)
	before := len(service.Received())
	if err := notify.Retry(context.Background(), func() error { return push.Send(context.Background(), sub, message) }); err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if len(service.Received()) != before+1 {
		t.Fatal("el reintento debía entregar el aviso")
	}

	// Un aviso que no entra en Web Push no sale.
	big := notify.Message{Title: strings.Repeat("x", 4000)}
	if err := push.Send(context.Background(), sub, big); err == nil {
		t.Fatal("un aviso de más de 4 KB no se manda")
	}
}
