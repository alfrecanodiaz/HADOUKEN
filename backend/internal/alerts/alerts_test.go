package alerts

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/notify/notifytest"
	"agente-hadoken/backend/internal/storage"
)

func TestCheckAboveWithHysteresisAndCooldown(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	alert := storage.Alert{ID: 1, Condition: storage.ConditionAbove, Value: 100, Armed: true, Active: true}
	alert, d := Check(alert, 99, now)
	if d.Fire || !alert.Armed || alert.LastValue != 99 {
		t.Fatalf("debajo del umbral no avisa: %+v %+v", alert, d)
	}
	alert, d = Check(alert, 100.2, now)
	if !d.Fire || alert.Armed || alert.LastFired == nil {
		t.Fatalf("al superar el umbral avisa y se desarma: %+v %+v", alert, d)
	}
	// Oscila alrededor del umbral: sin nuevo aviso hasta bajar del margen.
	for _, price := range []float64{99.8, 100.4, 99.6, 101} {
		alert, d = Check(alert, price, now.Add(time.Hour))
		if d.Fire {
			t.Fatalf("con %v no debía avisar (desarmada)", price)
		}
	}
	alert, _ = Check(alert, 99.4, now.Add(time.Hour))
	if !alert.Armed {
		t.Fatal("al bajar más del 0,5 % del umbral se vuelve a armar")
	}
	// Vuelve a cruzar dentro de los 30 minutos del último aviso: espera.
	alert.LastFired = ptr(now.Add(time.Hour))
	alert, d = Check(alert, 100.5, now.Add(time.Hour+10*time.Minute))
	if d.Fire || !alert.Armed {
		t.Fatalf("dentro de la pausa mínima no avisa pero sigue armada: %+v %+v", alert, d)
	}
	alert, d = Check(alert, 100.5, now.Add(time.Hour+31*time.Minute))
	if !d.Fire {
		t.Fatal("pasada la pausa mínima avisa")
	}
}

func TestCheckBelow(t *testing.T) {
	now := time.Now()
	alert := storage.Alert{Condition: storage.ConditionBelow, Value: 6900, Armed: true}
	alert, d := Check(alert, 6880, now)
	if !d.Fire || alert.Armed {
		t.Fatalf("debajo del valor avisa: %+v", d)
	}
	alert, _ = Check(alert, 6920, now)
	if alert.Armed {
		t.Fatal("6920 no supera el margen de 0,5 % (6934,5)")
	}
	alert, _ = Check(alert, 6940, now)
	if !alert.Armed {
		t.Fatal("6940 supera el margen y se vuelve a armar")
	}
}

func TestCheckChangePct(t *testing.T) {
	now := time.Now()
	alert := storage.Alert{Condition: storage.ConditionChangePct, Value: 5, Armed: true}
	alert, d := Check(alert, 100, now)
	if d.Fire || alert.BaseValue != 100 {
		t.Fatalf("sin referencia toma el primer valor: %+v", alert)
	}
	alert, d = Check(alert, 104.9, now)
	if d.Fire {
		t.Fatal("4,9 % no llega a 5 %")
	}
	alert, d = Check(alert, 94, now.Add(time.Minute))
	if !d.Fire || d.Change > -5.9 || d.Change < -6.1 || d.Reference != 100 || alert.BaseValue != 94 {
		t.Fatalf("bajó 6 %%: %+v %+v", alert, d)
	}
	alert, d = Check(alert, 99, now.Add(time.Hour))
	if !d.Fire || alert.BaseValue != 99 {
		t.Fatalf("subió 5,3 %% desde la nueva referencia: %+v %+v", alert, d)
	}
	if _, d := Check(alert, 0, now.Add(2*time.Hour)); d.Fire {
		t.Fatal("un valor cero se ignora")
	}
}

func TestMessageTexts(t *testing.T) {
	asset := storage.Alert{ID: 7, TargetKind: storage.AlertAsset, Target: "bitcoin", Condition: storage.ConditionAbove, Value: 100000}
	msg := Message(asset, Reading{Value: 100123.456, Name: "Bitcoin", Source: "CoinGecko"}, Decision{Fire: true})
	if msg.Title != "Bitcoin superó $100.000,00" || msg.Body() != "Ahora $100.123,46 · CoinGecko. Datos informativos, no asesoramiento financiero." || msg.Path != "/moneda/bitcoin" || msg.Tag != "alerta-7" {
		t.Fatalf("Message(asset) = %+v", msg)
	}
	pepe := storage.Alert{TargetKind: storage.AlertAsset, Target: "pepe", Condition: storage.ConditionBelow, Value: 0.0000081}
	if msg := Message(pepe, Reading{Value: 0.00000805, Name: "Pepe", Source: "CoinGecko"}, Decision{}); msg.Title != "Pepe bajó de $0,0000081" {
		t.Fatalf("precio chico = %q", msg.Title)
	}
	usd := storage.Alert{TargetKind: storage.AlertCurrency, Target: "USD", Source: storage.AlertSourceSell, Condition: storage.ConditionChangePct, Value: 1}
	msg = Message(usd, Reading{Value: 6880, Name: "Dólar en casas (mejor venta)", Source: "DolarPy", Where: "Cambios Chaco"}, Decision{Fire: true, Change: -1.2345, Reference: 6964})
	if msg.Title != "Dólar en casas (mejor venta) bajó 1,23\u00a0% desde ₲\u00a06.964" || !strings.HasPrefix(msg.Body(), "Ahora ₲\u00a06.880 en Cambios Chaco · DolarPy.") || msg.Path != "/#divisas" {
		t.Fatalf("Message(currency) = %+v", msg)
	}
	ars := storage.Alert{TargetKind: storage.AlertCurrency, Condition: storage.ConditionAbove, Value: 6}
	if msg := Message(ars, Reading{Value: 6.123, Name: "Peso argentino oficial BCP", Source: "BCP vía Frankfurter"}, Decision{}); msg.Title != "Peso argentino oficial BCP superó ₲\u00a06,00" {
		t.Fatalf("tasa chica = %q", msg.Title)
	}
}

func ptr(t time.Time) *time.Time { return &t }

type fixture struct {
	store   *storage.Store
	engine  *Engine
	push    *notifytest.Push
	pushURL string
	bot     *notifytest.Telegram
	now     time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "market.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	pushService := notifytest.NewPush()
	pushServer := httptest.NewServer(pushService)
	t.Cleanup(pushServer.Close)
	bot := notifytest.NewTelegram("123:token-de-prueba", "hadouken_prueba_bot")
	botServer := httptest.NewServer(bot)
	t.Cleanup(botServer.Close)
	pub, priv, _ := notify.GenerateVAPID()
	vapid, err := notify.ParseVAPID(pub, priv, "mailto:alertas@example.com")
	if err != nil {
		t.Fatal(err)
	}
	push := notify.NewWebPush(vapid, []string{strings.TrimPrefix(pushServer.URL, "http://")})
	pushService.BindServerKey(push.PublicKey())
	engine := New(store, push, notify.NewTelegram(botServer.URL, "123:token-de-prueba"), "https://hadouken.example", nil)
	f := &fixture{store: store, engine: engine, push: pushService, pushURL: pushServer.URL, bot: bot, now: time.Now().UTC()}
	engine.now = func() time.Time { return f.now }
	return f
}

func (f *fixture) setPrice(t *testing.T, price float64) {
	t.Helper()
	if err := f.store.SaveAssets(context.Background(), []storage.Asset{{ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Rank: 1, Price: price}}, f.now); err != nil {
		t.Fatal(err)
	}
}

func TestEngineDeliversByPushAndTelegram(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	user := "ana@correo.com.py"
	f.setPrice(t, 95000)

	// La persona activa las notificaciones del navegador y vincula Telegram.
	sub := f.push.Subscription(f.pushURL)
	if err := f.store.SavePushSubscription(ctx, storage.PushSubscription{UserKey: user, Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, "prueba"); err != nil {
		t.Fatal(err)
	}
	link, _, err := f.engine.LinkTelegram(ctx, user)
	if err != nil || !strings.HasPrefix(link, "https://t.me/hadouken_prueba_bot?start=") {
		t.Fatalf("LinkTelegram() = %q, %v", link, err)
	}
	code := strings.TrimPrefix(link, "https://t.me/hadouken_prueba_bot?start=")
	f.bot.UserSays(555, "ana_py", "/start "+code)
	if err := f.engine.PollTelegram(ctx, 0); err != nil {
		t.Fatalf("PollTelegram() error = %v", err)
	}
	if linked, err := f.store.TelegramLink(ctx, user); err != nil || linked.ChatID != 555 || linked.ChatName != "@ana_py" {
		t.Fatalf("TelegramLink() = %+v, %v", linked, err)
	}
	if sent := f.bot.Sent(); len(sent) != 1 || !strings.HasPrefix(sent[0].Text, "Listo") {
		t.Fatalf("respuesta del bot = %+v", sent)
	}
	// El mismo código no sirve dos veces (y el offset no repite el mensaje).
	f.bot.UserSays(556, "otro", "/start "+code)
	_ = f.engine.PollTelegram(ctx, 0)
	if sent := f.bot.Sent(); len(sent) != 2 || !strings.Contains(sent[1].Text, "venció") {
		t.Fatalf("código reusado = %+v", f.bot.Sent())
	}

	alert, err := f.store.CreateAlert(ctx, storage.Alert{UserKey: user, TargetKind: storage.AlertAsset, Target: "bitcoin",
		Condition: storage.ConditionAbove, Value: 100000, BaseValue: 95000, Channels: []string{storage.ChannelPush, storage.ChannelTelegram}})
	if err != nil {
		t.Fatal(err)
	}
	f.engine.Evaluate(ctx, storage.AlertAsset)
	if got := f.push.Received(); len(got) != 0 {
		t.Fatalf("todavía no debía avisar: %+v", got)
	}

	f.setPrice(t, 100250)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	got := f.push.Received()
	if len(got) != 1 || got[0].Message.Title != "Bitcoin superó $100.000,00" || got[0].Message.URL != "/moneda/bitcoin" {
		t.Fatalf("push recibido = %+v (rechazos %v)", got, f.push.Errors())
	}
	sent := f.bot.Sent()
	last := sent[len(sent)-1]
	if last.ChatID != 555 || last.ParseMode != "HTML" || !strings.HasPrefix(last.Plain, "Bitcoin superó $100.000,00\nAhora $100.250,00\nFuente: CoinGecko.") ||
		!strings.HasSuffix(last.Text, `<a href="https://hadouken.example/moneda/bitcoin">Ver en Hadouken</a>`) {
		t.Fatalf("Telegram recibido = %+v", last)
	}
	events, _ := f.store.AlertEvents(ctx, user, 10)
	if len(events) != 2 || events[0].DeliveredAt == nil || events[1].DeliveredAt == nil || events[0].Error != "" {
		t.Fatalf("avisos registrados = %+v", events)
	}

	// Sigue arriba: no repite.
	f.now = f.now.Add(2 * time.Hour)
	f.setPrice(t, 101000)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	if len(f.push.Received()) != 1 {
		t.Fatal("con la alerta desarmada no debía repetir")
	}
	// Baja (se rearma), vuelve a subir: avisa de nuevo.
	f.setPrice(t, 99000)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	f.setPrice(t, 100100)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	if len(f.push.Received()) != 2 {
		t.Fatalf("tras rearmarse debía avisar otra vez: %d avisos", len(f.push.Received()))
	}

	// El navegador se desuscribió (410): la suscripción se borra y queda el error.
	f.push.Gone()
	f.now = f.now.Add(2 * time.Hour)
	f.setPrice(t, 99000)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	f.setPrice(t, 100100)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	if subs, _ := f.store.PushSubscriptions(ctx, user); len(subs) != 0 {
		t.Fatalf("la suscripción vencida debía borrarse: %+v", subs)
	}
	// La persona bloqueó el bot: se desvincula.
	f.bot.Block(555)
	f.now = f.now.Add(2 * time.Hour)
	f.setPrice(t, 99000)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	f.setPrice(t, 100100)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	if _, err := f.store.TelegramLink(ctx, user); err == nil {
		t.Fatal("con el bot bloqueado el chat debía desvincularse")
	}
	events, _ = f.store.AlertEvents(ctx, user, 1)
	if len(events) != 1 || events[0].Error == "" || events[0].DeliveredAt != nil {
		t.Fatalf("el último aviso debía quedar con error: %+v", events)
	}
	_ = alert

	// /stop desvincula.
	link, _, _ = f.engine.LinkTelegram(ctx, user)
	f.bot.UserSays(777, "ana_py", "/start "+strings.TrimPrefix(link, "https://t.me/hadouken_prueba_bot?start="))
	f.bot.UserSays(777, "ana_py", "/stop")
	_ = f.engine.PollTelegram(ctx, 0)
	if _, err := f.store.TelegramLink(ctx, user); err == nil {
		t.Fatal("/stop debía desvincular el chat")
	}
}

func TestEngineCapsAlertsPerHour(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.setPrice(t, 50)
	user := "spam@correo.com.py"
	sub := f.push.Subscription(f.pushURL)
	_ = f.store.SavePushSubscription(ctx, storage.PushSubscription{UserKey: user, Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, "")
	for i := 0; i < MaxPerHour+5; i++ {
		if _, err := f.store.CreateAlert(ctx, storage.Alert{UserKey: user, TargetKind: storage.AlertAsset, Target: "bitcoin",
			Condition: storage.ConditionAbove, Value: float64(60 + i), Channels: []string{storage.ChannelPush}}); err != nil {
			t.Fatal(err)
		}
	}
	f.setPrice(t, 1000)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	if got := len(f.push.Received()); got != MaxPerHour {
		t.Fatalf("avisos en una hora = %d, quería el tope de %d", got, MaxPerHour)
	}
	// La hora siguiente salen las que quedaron armadas.
	f.now = f.now.Add(61 * time.Minute)
	f.engine.Evaluate(ctx, storage.AlertAsset)
	if got := len(f.push.Received()); got != MaxPerHour+5 {
		t.Fatalf("pasada la hora debían salir las demás: %d", got)
	}
}

func TestEngineCurrencyAlerts(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	user := "beto@correo.com.py"
	link, _, _ := f.engine.LinkTelegram(ctx, user)
	f.bot.UserSays(9, "beto", "/start "+strings.TrimPrefix(link, "https://t.me/hadouken_prueba_bot?start="))
	_ = f.engine.PollTelegram(ctx, 0)
	day := f.now.Format("2006-01-02")
	if err := f.store.SaveFX(ctx, []storage.FXRate{{Provider: storage.ProviderBCP, Base: "USD", Currency: "PYG", Rate: 6900, RateDate: day, UpdatedAt: f.now}}); err != nil {
		t.Fatal(err)
	}
	quotes := []storage.ExchangeQuote{
		{Source: "dolarpy", House: "chaco", HouseName: "Cambios Chaco", Currency: "USD", Buy: 6850, Sell: 6950, QuotedAt: f.now},
		{Source: "dolarpy", House: "maxi", HouseName: "Maxicambios", Currency: "USD", Buy: 6870, Sell: 6940, QuotedAt: f.now},
	}
	if err := f.store.SaveExchangeQuotes(ctx, quotes, f.now); err != nil {
		t.Fatal(err)
	}
	reading, ok, err := f.engine.Read(ctx, storage.AlertCurrency, "USD", storage.AlertSourceSell)
	if err != nil || !ok || reading.Value != 6940 || reading.Where != "Maxicambios" || reading.Source != "DolarPy" {
		t.Fatalf("Read(casas, venta) = %+v, %v, %v", reading, ok, err)
	}
	if reading, ok, _ := f.engine.Read(ctx, storage.AlertCurrency, "USD", storage.AlertSourceBCP); !ok || reading.Value != 6900 {
		t.Fatalf("Read(BCP) = %+v", reading)
	}
	for _, a := range []storage.Alert{
		{Source: storage.AlertSourceBCP, Condition: storage.ConditionAbove, Value: 7000},
		{Source: storage.AlertSourceSell, Condition: storage.ConditionBelow, Value: 6900},
	} {
		a.UserKey, a.TargetKind, a.Target, a.Channels = user, storage.AlertCurrency, "USD", []string{storage.ChannelTelegram}
		if _, err := f.store.CreateAlert(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	before := len(f.bot.Sent())
	f.engine.Evaluate(ctx, storage.AlertCurrency)
	if len(f.bot.Sent()) != before {
		t.Fatal("todavía no debía avisar")
	}
	f.now = f.now.Add(time.Minute)
	_ = f.store.SaveFX(ctx, []storage.FXRate{{Provider: storage.ProviderBCP, Base: "USD", Currency: "PYG", Rate: 7012.4, RateDate: day, UpdatedAt: f.now}})
	quotes[1].Sell, quotes[1].QuotedAt = 6890, f.now
	_ = f.store.SaveExchangeQuotes(ctx, quotes, f.now)
	f.engine.Evaluate(ctx, storage.AlertCurrency)
	sent := f.bot.Sent()[before:]
	if len(sent) != 2 {
		t.Fatalf("avisos = %+v", sent)
	}
	texts := sent[0].Plain + "\n" + sent[1].Plain
	if !strings.Contains(texts, "Dólar oficial BCP superó ₲\u00a07.000\nAhora ₲\u00a07.012\nFuente: BCP vía Frankfurter") ||
		!strings.Contains(texts, "Dólar en casas (mejor venta) bajó de ₲\u00a06.900\nAhora ₲\u00a06.890 en Maxicambios\nFuente: DolarPy") {
		t.Fatalf("textos = %s", texts)
	}

	// Con la pizarra vieja (más de 3 h) no se dispara nada.
	f.now = f.now.Add(4 * time.Hour)
	if _, ok, _ := f.engine.Read(ctx, storage.AlertCurrency, "USD", storage.AlertSourceSell); ok {
		t.Fatal("un dato viejo no debía contar")
	}
}

func TestSendTestAndDisabledEngine(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if results := f.engine.SendTest(ctx, "nadie"); len(results) != 0 {
		t.Fatalf("sin canales no hay prueba: %+v", results)
	}
	sub := f.push.Subscription(f.pushURL)
	_ = f.store.SavePushSubscription(ctx, storage.PushSubscription{UserKey: "ana", Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, "")
	results := f.engine.SendTest(ctx, "ana")
	if len(results) != 1 || results[storage.ChannelPush] != "" || len(f.push.Received()) != 1 {
		t.Fatalf("SendTest() = %+v", results)
	}
	off := New(f.store, nil, nil, "", nil)
	if off.Enabled() || off.PushEnabled() || off.TelegramEnabled() {
		t.Fatal("sin canales el motor queda apagado")
	}
	off.Evaluate(ctx, storage.AlertAsset) // no hace nada ni falla
	var nilEngine *Engine
	if nilEngine.Enabled() {
		t.Fatal("un motor nil queda apagado")
	}
}
