package alerts

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"agente-hadoken/backend/internal/notify"
	"agente-hadoken/backend/internal/storage"
)

// fakeChannel es un canal en memoria: prueba la base común sin servicios.
type fakeChannel struct {
	name      string
	reachable bool
	fail      []error // errores a devolver en orden; después, éxito
	got       []notify.Notice
}

func (c *fakeChannel) Name() string { return c.name }
func (c *fakeChannel) Reachable(context.Context, string) (bool, error) {
	return c.reachable, nil
}
func (c *fakeChannel) Send(_ context.Context, _ string, n notify.Notice) error {
	if len(c.fail) > 0 {
		err := c.fail[0]
		c.fail = c.fail[1:]
		return err
	}
	c.got = append(c.got, n)
	return nil
}

func TestDispatcherDeliversAndRecords(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(filepath.Join(t.TempDir(), "market.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	ok := &fakeChannel{name: "push", reachable: true, fail: []error{&notify.RetryAfterError{Service: "x", After: 10 * time.Millisecond}}}
	broken := &fakeChannel{name: "telegram", fail: []error{errors.New("Telegram no respondió"), errors.New("Telegram no respondió")}}
	d := NewDispatcher(store, func() time.Time { return now }, ok, nil, broken)
	if !d.Has("push") || !d.Has("telegram") || d.Has("correo") || d.Empty() {
		t.Fatal("canales configurados")
	}
	alert, err := store.CreateAlert(ctx, storage.Alert{UserKey: "ana", TargetKind: storage.AlertAsset, Target: "bitcoin",
		Condition: storage.ConditionAbove, Value: 1, Channels: []string{"push", "telegram", "correo"}})
	if err != nil {
		t.Fatal(err)
	}
	d.Deliver(ctx, alert, notify.Notice{Title: " Bitcoin\nsuperó $1 ", Detail: "Ahora $2", Source: "CoinGecko"}, 2)
	// El canal que pidió esperar poco se reintentó y recibió el aviso ya normalizado.
	if len(ok.got) != 1 || ok.got[0].Title != "Bitcoin superó $1" {
		t.Fatalf("push recibió %+v", ok.got)
	}
	events, _ := store.AlertEvents(ctx, "ana", 10)
	if len(events) != 3 {
		t.Fatalf("un registro por canal: %+v", events)
	}
	byChannel := map[string]storage.AlertEvent{}
	for _, e := range events {
		byChannel[e.Channel] = e
	}
	if e := byChannel["push"]; e.DeliveredAt == nil || e.Error != "" || e.Body != "Ahora $2 · CoinGecko. "+notify.Disclaimer {
		t.Fatalf("push = %+v", e)
	}
	if e := byChannel["telegram"]; e.DeliveredAt != nil || e.Error != "Telegram no respondió" {
		t.Fatalf("telegram = %+v", e)
	}
	if e := byChannel["correo"]; e.Error != "El canal no está configurado en este servidor." {
		t.Fatalf("canal desconocido = %+v", e)
	}

	// La prueba va solo a los canales con destino.
	results := d.Test(ctx, "ana", notify.Notice{Title: "Prueba"})
	if len(results) != 1 || results["push"] != "" {
		t.Fatalf("Test() = %+v", results)
	}
	// Un aviso sin título no se manda ni se registra.
	d.Deliver(ctx, alert, notify.Notice{}, 2)
	if events, _ := store.AlertEvents(ctx, "ana", 10); len(events) != 3 {
		t.Fatal("un aviso vacío no se registra")
	}
}
