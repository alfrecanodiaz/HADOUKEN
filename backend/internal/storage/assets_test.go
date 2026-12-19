package storage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMergeFallbackAssetsUpdatesExistingSymbol(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	now := time.Now().UTC()

	if err := store.SaveAssets(ctx, []Asset{{
		ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Image: "https://img/btc.png",
		Rank: 1, Price: 100, MarketCap: 1000, Volume24h: 10,
	}}, now); err != nil {
		t.Fatalf("SaveAssets() error = %v", err)
	}

	later := now.Add(time.Minute)
	if err := store.MergeFallbackAssets(ctx, []Asset{
		{ID: "btc", Symbol: "BTC", Name: "BTC", Price: 110, High24h: 115, Low24h: 95, Change24h: 10},
		{ID: "newcoin", Symbol: "NEWCOIN", Name: "NEWCOIN", Price: 1, Volume24h: 5},
	}, later); err != nil {
		t.Fatalf("MergeFallbackAssets() error = %v", err)
	}

	assets, total, err := store.Assets(ctx, AssetQuery{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("Assets() error = %v", err)
	}
	if total != 2 {
		t.Fatalf("total = %d, want 2 (sin duplicado btc)", total)
	}
	btc := assets[0]
	if btc.ID != "bitcoin" || btc.Price != 110 || btc.MarketCap != 1000 || btc.Image == "" {
		t.Fatalf("bitcoin no se actualizó correctamente: %+v", btc)
	}
	if assets[1].ID != "newcoin" || assets[1].Rank != 0 {
		t.Fatalf("símbolo nuevo mal insertado: %+v", assets[1])
	}

	history, err := store.History(ctx, "bitcoin", now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("History() error = %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history = %d puntos, want 2", len(history))
	}
}

func TestRemoveFallbackDuplicates(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	now := time.Now().UTC()

	// Estado que dejaba la versión anterior: "bitcoin" de CoinGecko + "btc" de Binance.
	if err := store.SaveAssets(ctx, []Asset{
		{ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Image: "https://img/btc.png", Rank: 1, Price: 100, MarketCap: 1000},
		{ID: "btc", Symbol: "BTC", Name: "BTC", Price: 101},
		{ID: "neo", Symbol: "NEO", Name: "NEO", Price: 1},
	}, now); err != nil {
		t.Fatalf("SaveAssets() error = %v", err)
	}

	removed, err := store.RemoveFallbackDuplicates(ctx)
	if err != nil {
		t.Fatalf("RemoveFallbackDuplicates() error = %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	_, total, err := store.Assets(ctx, AssetQuery{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("Assets() error = %v", err)
	}
	if total != 2 {
		t.Fatalf("total = %d, want 2 (bitcoin y neo)", total)
	}
}

func TestAssetByID(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	if err := store.SaveAssets(ctx, []Asset{{
		ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Rank: 1, Price: 100,
		MarketCap: 1000, SparklineIn7d: []float64{90, 95, 100},
	}}, time.Now().UTC()); err != nil {
		t.Fatalf("SaveAssets() error = %v", err)
	}
	asset, err := store.AssetByID(ctx, "bitcoin")
	if err != nil {
		t.Fatalf("AssetByID() error = %v", err)
	}
	if asset.Name != "Bitcoin" || asset.Price != 100 || len(asset.SparklineIn7d) != 3 {
		t.Fatalf("AssetByID() = %+v", asset)
	}
	if _, err := store.AssetByID(ctx, "no-existe"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AssetByID(no-existe) error = %v, quería ErrNotFound", err)
	}
}
