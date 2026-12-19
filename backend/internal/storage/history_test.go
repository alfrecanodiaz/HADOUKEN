package storage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func seedAssets(t *testing.T, store *Store, ids ...string) {
	t.Helper()
	assets := make([]Asset, 0, len(ids))
	for i, id := range ids {
		assets = append(assets, Asset{ID: id, Symbol: id[:3], Name: id, Rank: i + 1, Price: 100, SparklineIn7d: []float64{}})
	}
	if err := store.SaveAssets(context.Background(), assets, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func historyTimes(t *testing.T, store *Store, id string) []time.Time {
	t.Helper()
	points, err := store.History(context.Background(), id, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]time.Time, len(points))
	for i, point := range points {
		out[i] = point.At
	}
	return out
}

func TestCompactHistoryEscalonada(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	seedAssets(t, store, "bitcoin")
	if _, err := store.db.ExecContext(ctx, `DELETE FROM price_history`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 12, 30, 0, 0, time.UTC)
	points := []PricePoint{}
	add := func(at time.Time, price float64) { points = append(points, PricePoint{At: at, Price: price}) }
	// Últimas 24 h: puntos por minuto que no se tocan.
	for i := 0; i < 5; i++ {
		add(now.Add(-time.Duration(i)*time.Minute), 100+float64(i))
	}
	// Hace 3 días: cuatro puntos en la misma hora; queda el último.
	hourStart := now.Add(-72 * time.Hour).Truncate(time.Hour)
	for i := 0; i < 4; i++ {
		add(hourStart.Add(time.Duration(i*15)*time.Minute), 200+float64(i))
	}
	// Hace 120 días: tres puntos en el mismo día; queda el último.
	dayStart := now.Add(-120 * 24 * time.Hour).Truncate(24 * time.Hour)
	for i := 0; i < 3; i++ {
		add(dayStart.Add(time.Duration(i*6)*time.Hour), 300+float64(i))
	}
	if _, err := store.SaveHistoryPoints(ctx, "bitcoin", points); err != nil {
		t.Fatal(err)
	}
	removed, err := store.CompactHistory(ctx, now, true)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 5 {
		t.Fatalf("CompactHistory() borró %d puntos, want 5", removed)
	}
	all, err := store.History(ctx, "bitcoin", time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 7 {
		t.Fatalf("quedaron %d puntos, want 7", len(all))
	}
	if all[0].Price != 302 || all[1].Price != 203 {
		t.Fatalf("debía quedar el cierre de cada tramo: día %v, hora %v", all[0].Price, all[1].Price)
	}
	// La compactación periódica (sin full) no rompe nada y no vuelve a borrar.
	if removed, err := store.CompactHistory(ctx, now, false); err != nil || removed != 0 {
		t.Fatalf("segunda compactación = %d, %v", removed, err)
	}
}

func TestCompactAssetHistorySoloEseActivo(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	seedAssets(t, store, "bitcoin", "ethereum")
	now := time.Now().UTC()
	old := now.Add(-48 * time.Hour).Truncate(time.Hour)
	pair := []PricePoint{{At: old, Price: 1}, {At: old.Add(10 * time.Minute), Price: 2}}
	for _, id := range []string{"bitcoin", "ethereum"} {
		if _, err := store.SaveHistoryPoints(ctx, id, pair); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CompactAssetHistory(ctx, "bitcoin", now); err != nil {
		t.Fatal(err)
	}
	// SaveAssets dejó además un punto propio de cada uno.
	if got := len(historyTimes(t, store, "bitcoin")); got != 2 {
		t.Fatalf("bitcoin tiene %d puntos, want 2", got)
	}
	if got := len(historyTimes(t, store, "ethereum")); got != 3 {
		t.Fatalf("ethereum tiene %d puntos, want 3 (no se debía tocar)", got)
	}
}

func TestSaveHistoryPointsNoPisaLoPropio(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	seedAssets(t, store, "bitcoin")
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if _, err := store.SaveHistoryPoints(ctx, "bitcoin", []PricePoint{{At: at, Price: 10}}); err != nil {
		t.Fatal(err)
	}
	saved, err := store.SaveHistoryPoints(ctx, "bitcoin", []PricePoint{{At: at, Price: 99}, {At: at.Add(time.Hour), Price: 11}, {At: at, Price: -1}})
	if err != nil || saved != 1 {
		t.Fatalf("SaveHistoryPoints() = %d, %v; want 1 nuevo", saved, err)
	}
	points, _ := store.History(ctx, "bitcoin", at)
	if points[0].Price != 10 {
		t.Fatalf("el punto existente cambió a %v", points[0].Price)
	}
}

func TestColaDeCargaInicial(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	seedAssets(t, store, "bitcoin", "ethereum", "tether", "solana")
	now := time.Now().UTC()
	next := func() string {
		t.Helper()
		job, ok, err := store.NextBackfill(ctx, 3, now, time.Hour, 7*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return ""
		}
		return job.AssetID
	}
	// Una ficha abierta pasa adelante, aunque esté fuera del top 3.
	if err := store.RequestBackfill(ctx, "solana", now); err != nil {
		t.Fatal(err)
	}
	if err := store.RequestBackfill(ctx, "no-existe", now); err != nil {
		t.Fatal(err)
	}
	if got := next(); got != "solana" {
		t.Fatalf("primero = %q, want solana", got)
	}
	if status, _, _ := store.BackfillStatus(ctx, "solana"); status != BackfillRequested {
		t.Fatalf("estado = %q, want requested", status)
	}
	if err := store.FinishBackfill(ctx, "solana", "coingecko", 400, nil, now); err != nil {
		t.Fatal(err)
	}
	if status, source, _ := store.BackfillStatus(ctx, "solana"); status != BackfillDone || source != "coingecko" {
		t.Fatalf("estado = %q %q, want done coingecko", status, source)
	}
	// Después, el top por ranking.
	for _, want := range []string{"bitcoin", "ethereum", "tether"} {
		got := next()
		if got != want {
			t.Fatalf("siguiente = %q, want %q", got, want)
		}
		if want == "tether" {
			_ = store.FinishBackfill(ctx, want, "", 0, errors.New("sin datos"), now)
			continue
		}
		_ = store.FinishBackfill(ctx, want, "binance", 10, nil, now)
	}
	// El fallido espera una hora antes de reintentar; mientras, la ficha lo ve en curso.
	if got := next(); got != "" {
		t.Fatalf("no debía quedar nada, quedó %q", got)
	}
	if status, _, _ := store.BackfillStatus(ctx, "tether"); status != BackfillRequested {
		t.Fatalf("tether = %q, want requested mientras reintenta", status)
	}
	job, ok, _ := store.NextBackfill(ctx, 3, now.Add(2*time.Hour), time.Hour, 7*24*time.Hour)
	if !ok || job.AssetID != "tether" || job.Price != 100 {
		t.Fatalf("reintento = %+v %v", job, ok)
	}
	for i := 0; i < BackfillMaxAttempts; i++ {
		_ = store.FinishBackfill(ctx, "tether", "", 0, errors.New("sin datos"), now)
	}
	if status, _, _ := store.BackfillStatus(ctx, "tether"); status != BackfillFailed {
		t.Fatalf("tether = %q, want failed tras %d intentos", status, BackfillMaxAttempts)
	}
	// Una semana después se rellenan huecos de los cargados del top; un fallo
	// en ese relleno no los marca como fallidos.
	job, ok, _ = store.NextBackfill(ctx, 3, now.Add(8*24*time.Hour), time.Hour, 7*24*time.Hour)
	if !ok || job.AssetID != "bitcoin" {
		t.Fatalf("relleno = %+v %v, want bitcoin", job, ok)
	}
	_ = store.FinishBackfill(ctx, "bitcoin", "", 0, errors.New("429"), now.Add(8*24*time.Hour))
	if status, _, _ := store.BackfillStatus(ctx, "bitcoin"); status != BackfillDone {
		t.Fatalf("bitcoin = %q, want done", status)
	}
}
