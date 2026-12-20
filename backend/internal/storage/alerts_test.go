package storage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAlertsCRUDAndState(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	user := "ana@correo.com.py"
	created, err := store.CreateAlert(ctx, Alert{UserKey: user, TargetKind: AlertAsset, Target: "bitcoin", Condition: ConditionAbove,
		Value: 100000, BaseValue: 95000, Channels: []string{ChannelPush, ChannelTelegram}})
	if err != nil || created.ID == 0 || !created.Active || !created.Armed {
		t.Fatalf("CreateAlert() = %+v, %v", created, err)
	}
	if _, err := store.CreateAlert(ctx, Alert{UserKey: user, TargetKind: AlertCurrency, Target: "USD", Source: AlertSourceSell,
		Condition: ConditionChangePct, Value: 1, Channels: []string{ChannelTelegram}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAlert(ctx, Alert{UserKey: "otro", TargetKind: AlertAsset, Target: "bitcoin", Condition: ConditionBelow,
		Value: 1, Channels: []string{ChannelPush}}); err != nil {
		t.Fatal(err)
	}
	list, err := store.Alerts(ctx, user)
	if err != nil || len(list) != 2 || list[1].ID != created.ID || len(list[1].Channels) != 2 || list[0].Source != AlertSourceSell {
		t.Fatalf("Alerts() = %+v, %v", list, err)
	}
	active, err := store.ActiveAlerts(ctx, AlertAsset)
	if err != nil || len(active) != 2 {
		t.Fatalf("ActiveAlerts(asset) = %d, %v", len(active), err)
	}

	fired := time.Date(2026, 12, 20, 10, 0, 0, 123456789, time.UTC)
	created.Armed, created.LastValue, created.BaseValue = false, 100500, 100500
	created.LastFired = &fired
	if err := store.UpdateAlertState(ctx, created); err != nil {
		t.Fatal(err)
	}
	got, err := store.AlertByID(ctx, user, created.ID)
	if err != nil || got.Armed || got.LastValue != 100500 || got.LastFired == nil || !got.LastFired.Equal(fired.Truncate(time.Microsecond)) {
		t.Fatalf("AlertByID() tras evaluar = %+v, %v", got, err)
	}
	if _, err := store.AlertByID(ctx, "otro", created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("alerta ajena: %v", err)
	}

	if err := store.SetAlertActive(ctx, user, created.ID, false, 0); err != nil {
		t.Fatal(err)
	}
	if active, _ := store.ActiveAlerts(ctx, AlertAsset); len(active) != 1 {
		t.Fatalf("pausada: quedaron %d activas", len(active))
	}
	if err := store.SetAlertActive(ctx, user, created.ID, true, 99000); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.AlertByID(ctx, user, created.ID); !got.Active || !got.Armed || got.BaseValue != 99000 {
		t.Fatalf("reactivada = %+v", got)
	}
	if err := store.SetAlertActive(ctx, "otro", created.ID, true, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pausar alerta ajena: %v", err)
	}

	now := time.Now().UTC()
	delivered := now
	for _, event := range []AlertEvent{
		{AlertID: created.ID, TriggeredAt: now.Add(-2 * time.Hour), Value: 1, Channel: ChannelPush, Title: "vieja"},
		{AlertID: created.ID, TriggeredAt: now, Value: 2, Channel: ChannelPush, Title: "nueva", DeliveredAt: &delivered},
		{AlertID: created.ID, TriggeredAt: now, Value: 2, Channel: ChannelTelegram, Title: "nueva", Error: "Telegram no está vinculado"},
	} {
		if err := store.AddAlertEvent(ctx, user, event); err != nil {
			t.Fatal(err)
		}
	}
	events, err := store.AlertEvents(ctx, user, 10)
	if err != nil || len(events) != 3 || events[0].Title != "nueva" || events[2].Title != "vieja" {
		t.Fatalf("AlertEvents() = %+v, %v", events, err)
	}
	if count, err := store.CountAlertEventsSince(ctx, user, now.Add(-time.Hour)); err != nil || count != 1 {
		t.Fatalf("CountAlertEventsSince() = %d, %v (cuenta alertas, no canales)", count, err)
	}
	if removed, err := store.CleanupAlertEvents(ctx, now.Add(-time.Hour)); err != nil || removed != 1 {
		t.Fatalf("CleanupAlertEvents() = %d, %v", removed, err)
	}
	if err := store.DeleteAlert(ctx, user, created.ID); err != nil {
		t.Fatal(err)
	}
	if events, _ := store.AlertEvents(ctx, user, 10); len(events) != 0 {
		t.Fatalf("al borrar la alerta debían borrarse sus avisos: %+v", events)
	}
	if err := store.DeleteAlert(ctx, user, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("borrar dos veces: %v", err)
	}
}

func TestAlertsLimit(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	for i := 0; i < MaxAlertsPerUser; i++ {
		if _, err := store.CreateAlert(ctx, Alert{UserKey: "u", TargetKind: AlertAsset, Target: "bitcoin", Condition: ConditionAbove, Value: float64(i + 1), Channels: []string{ChannelPush}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateAlert(ctx, Alert{UserKey: "u", TargetKind: AlertAsset, Target: "bitcoin", Condition: ConditionAbove, Value: 1, Channels: []string{ChannelPush}}); !errors.Is(err, ErrTooManyAlerts) {
		t.Fatalf("pasado el máximo: %v", err)
	}
}

func TestPushSubscriptionsAndTelegramLinks(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	sub := PushSubscription{UserKey: "ana", Endpoint: "https://fcm.googleapis.com/fcm/send/1", P256dh: "clave", Auth: "secreto"}
	if err := store.SavePushSubscription(ctx, sub, "Firefox"); err != nil {
		t.Fatal(err)
	}
	// El mismo navegador en otra cuenta se mueve, no se duplica.
	sub.UserKey, sub.Auth = "beto", "otro"
	if err := store.SavePushSubscription(ctx, sub, "Firefox"); err != nil {
		t.Fatal(err)
	}
	if subs, _ := store.PushSubscriptions(ctx, "ana"); len(subs) != 0 {
		t.Fatalf("ana tiene %d suscripciones, quería 0", len(subs))
	}
	subs, err := store.PushSubscriptions(ctx, "beto")
	if err != nil || len(subs) != 1 || subs[0].Auth != "otro" {
		t.Fatalf("PushSubscriptions(beto) = %+v, %v", subs, err)
	}
	if err := store.MarkPushResult(ctx, subs[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPushResult(ctx, subs[0].ID, true); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxPushPerUser+2; i++ {
		_ = store.SavePushSubscription(ctx, PushSubscription{UserKey: "carla", Endpoint: "https://fcm.googleapis.com/fcm/send/c" + string(rune('a'+i)), P256dh: "k", Auth: "a"}, "")
	}
	if subs, _ := store.PushSubscriptions(ctx, "carla"); len(subs) != MaxPushPerUser {
		t.Fatalf("carla tiene %d suscripciones, quería %d", len(subs), MaxPushPerUser)
	}
	if err := store.DeletePushSubscription(ctx, "beto", sub.Endpoint); err != nil {
		t.Fatal(err)
	}
	if subs, _ := store.PushSubscriptions(ctx, "beto"); len(subs) != 0 {
		t.Fatal("la suscripción debía borrarse")
	}

	now := time.Now().UTC()
	if err := store.SaveTelegramCode(ctx, "ana", "hash-viejo", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveTelegramCode(ctx, "ana", "hash-1", now.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsumeTelegramCode(ctx, "hash-viejo", 42, "@ana", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("un código reemplazado no debía valer: %v", err)
	}
	user, err := store.ConsumeTelegramCode(ctx, "hash-1", 42, "@ana", now)
	if err != nil || user != "ana" {
		t.Fatalf("ConsumeTelegramCode() = %q, %v", user, err)
	}
	if _, err := store.ConsumeTelegramCode(ctx, "hash-1", 42, "@ana", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("un código no debía valer dos veces: %v", err)
	}
	link, err := store.TelegramLink(ctx, "ana")
	if err != nil || link.ChatID != 42 || link.ChatName != "@ana" {
		t.Fatalf("TelegramLink() = %+v, %v", link, err)
	}
	if err := store.SaveTelegramCode(ctx, "beto", "hash-2", now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsumeTelegramCode(ctx, "hash-2", 7, "@beto", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("un código vencido no debía valer: %v", err)
	}
	// El mismo chat vinculado desde otra cuenta pasa a esa cuenta.
	_ = store.SaveTelegramCode(ctx, "beto", "hash-3", now.Add(time.Minute))
	if _, err := store.ConsumeTelegramCode(ctx, "hash-3", 42, "@ana", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TelegramLink(ctx, "ana"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("el chat debía pasar a beto: %v", err)
	}
	if removed, err := store.DeleteTelegramChat(ctx, 42); err != nil || !removed {
		t.Fatalf("DeleteTelegramChat() = %v, %v", removed, err)
	}

	if value, err := store.WorkerState(ctx, "telegram:offset"); err != nil || value != "" {
		t.Fatalf("WorkerState() vacío = %q, %v", value, err)
	}
	_ = store.SetWorkerState(ctx, "telegram:offset", "10")
	_ = store.SetWorkerState(ctx, "telegram:offset", "11")
	if value, _ := store.WorkerState(ctx, "telegram:offset"); value != "11" {
		t.Fatalf("WorkerState() = %q", value)
	}
}
