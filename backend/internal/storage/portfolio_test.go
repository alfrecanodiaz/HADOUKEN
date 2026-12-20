package storage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPortfolioTxCRUD(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	now := time.Now().UTC()
	if err := store.SaveAssets(ctx, []Asset{
		{ID: "bitcoin", Symbol: "BTC", Name: "Bitcoin", Rank: 1, Price: 100000},
		{ID: "ethereum", Symbol: "ETH", Name: "Ethereum", Rank: 2, Price: 3000},
	}, now); err != nil {
		t.Fatalf("SaveAssets() error = %v", err)
	}
	user := "ana@correo.com.py"
	at := time.Date(2026, 12, 1, 13, 30, 0, 123456789, time.UTC)
	first, err := store.AddPortfolioTx(ctx, user, PortfolioTx{AssetID: "bitcoin", Side: SideBuy, Quantity: 0.05, Price: 90000, ExecutedAt: at, Note: "primera"})
	if err != nil || first.ID == 0 || first.Currency != "USD" {
		t.Fatalf("AddPortfolioTx() = %+v, %v", first, err)
	}
	if _, err := store.AddPortfolioTx(ctx, user, PortfolioTx{AssetID: "ethereum", Side: SideBuy, Quantity: 1, Price: 20_000_000, Currency: CurrencyPYG, ExecutedAt: at.Add(-time.Hour)}); err != nil {
		t.Fatalf("AddPortfolioTx(eth) error = %v", err)
	}
	if _, err := store.AddPortfolioTx(ctx, user, PortfolioTx{AssetID: "no-existe", Side: SideBuy, Quantity: 1, Price: 1, ExecutedAt: at}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("activo inexistente: %v", err)
	}
	if _, err := store.AddPortfolioTx(ctx, "otro@correo.com.py", PortfolioTx{AssetID: "bitcoin", Side: SideBuy, Quantity: 1, Price: 1, ExecutedAt: at}); err != nil {
		t.Fatal(err)
	}
	txs, err := store.PortfolioTxs(ctx, user)
	if err != nil || len(txs) != 2 {
		t.Fatalf("PortfolioTxs() = %+v, %v", txs, err)
	}
	if txs[0].AssetID != "ethereum" || txs[0].Currency != CurrencyPYG || txs[0].Price != 20_000_000 || txs[1].AssetID != "bitcoin" {
		t.Fatalf("orden cronológico incorrecto: %+v", txs)
	}
	got := txs[1]
	if !got.ExecutedAt.Equal(at.Truncate(time.Microsecond)) || got.Quantity != 0.05 || got.Price != 90000 || got.Note != "primera" || got.Side != SideBuy {
		t.Fatalf("operación leída = %+v", got)
	}
	if err := store.DeletePortfolioTx(ctx, "otro@correo.com.py", first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("borrar operación ajena: %v", err)
	}
	if err := store.DeletePortfolioTx(ctx, user, first.ID); err != nil {
		t.Fatalf("DeletePortfolioTx() error = %v", err)
	}
	if txs, _ := store.PortfolioTxs(ctx, user); len(txs) != 1 {
		t.Fatalf("quedaron %d operaciones, quería 1", len(txs))
	}
	assets, err := store.AssetsByIDs(ctx, []string{"bitcoin", "no-existe", "bitcoin"})
	if err != nil || len(assets) != 1 || assets["bitcoin"].Name != "Bitcoin" {
		t.Fatalf("AssetsByIDs() = %+v, %v", assets, err)
	}
}
