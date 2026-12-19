package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agente-hadoken/backend/internal/storage"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("leer fixture %s: %v", name, err)
	}
	return data
}

func byHouse(quotes []storage.ExchangeQuote) map[string]storage.ExchangeQuote {
	out := map[string]storage.ExchangeQuote{}
	for _, quote := range quotes {
		out[quote.House+"|"+quote.Branch] = quote
	}
	return out
}

func TestParseBCPRatesInvierteAGuaraniesPorUnidad(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	rates, err := ParseBCPRates(fixture(t, "bcp_latest.json"), now)
	if err != nil {
		t.Fatalf("ParseBCPRates() error = %v", err)
	}
	if len(rates) != 4 {
		t.Fatalf("len = %d, want 4 (sin PYG ni tasa 0)", len(rates))
	}
	got := map[string]storage.FXRate{}
	for _, rate := range rates {
		got[rate.Base] = rate
	}
	usd := got["USD"]
	if usd.Provider != storage.ProviderBCP || usd.Currency != "PYG" || usd.RateDate != "2026-12-04" {
		t.Fatalf("USD mal etiquetado: %+v", usd)
	}
	if usd.Rate < 6312.5 || usd.Rate > 6312.7 {
		t.Fatalf("USD = %v, want ≈ 6312,61", usd.Rate)
	}
	if ars := got["ARS"].Rate; ars < 5.2 || ars > 5.3 {
		t.Fatalf("ARS = %v, want ≈ 5,23", ars)
	}
}

func TestParseBCPRatesVacio(t *testing.T) {
	if _, err := ParseBCPRates([]byte(`[]`), time.Now()); err == nil {
		t.Fatal("se esperaba error con respuesta vacía")
	}
	if _, err := ParseBCPRates([]byte(`{"error":"x"}`), time.Now()); err == nil {
		t.Fatal("se esperaba error con un objeto en vez de lista")
	}
}

func TestParseDolarPy(t *testing.T) {
	quotes, err := ParseDolarPy(fixture(t, "dolarpy.json"))
	if err != nil {
		t.Fatalf("ParseDolarPy() error = %v", err)
	}
	houses := byHouse(quotes)
	if _, ok := houses["euro|"]; ok {
		t.Fatal("Eurocambios vino en 0 y debía descartarse")
	}
	if len(quotes) != 12 {
		t.Fatalf("len = %d, want 12", len(quotes))
	}
	chaco := houses["chaco|"]
	if chaco.HouseName != "Cambios Chaco" || chaco.Buy != 6270 || chaco.Sell != 6350 || chaco.Currency != "USD" {
		t.Fatalf("Chaco mal leído: %+v", chaco)
	}
	if gnb := houses["gnb|"]; gnb.Buy != 6220 || gnb.Sell != 6380 {
		t.Fatalf("cifras en texto es-PY mal leídas: %+v", gnb)
	}
	// 11:20 en Asunción (UTC−3) = 14:20 UTC.
	want := time.Date(2026, 12, 4, 14, 20, 0, 0, time.UTC)
	if !chaco.QuotedAt.Equal(want) {
		t.Fatalf("QuotedAt = %v, want %v", chaco.QuotedAt, want)
	}
	if _, ok := houses["bcp|"]; !ok {
		t.Fatal("falta la referencia del BCP")
	}
}

func TestParseVolpe(t *testing.T) {
	quotes, err := ParseVolpe(fixture(t, "volpe_usd.json"), "usd")
	if err != nil {
		t.Fatalf("ParseVolpe() error = %v", err)
	}
	if len(quotes) != 3 {
		t.Fatalf("len = %d, want 3 (Amambay vino en 0)", len(quotes))
	}
	houses := byHouse(quotes)
	central := houses["chaco|Casa Central"]
	if central.Buy != 6272 || central.Sell != 6348 || central.Currency != "USD" || central.Source != SourceVolpe {
		t.Fatalf("sucursal mal leída: %+v", central)
	}
	if !central.QuotedAt.Equal(time.Date(2026, 12, 4, 14, 12, 40, 0, time.UTC)) {
		t.Fatalf("fecha ISO mal leída: %v", central.QuotedAt)
	}
	maxi := houses["maxi|"]
	if maxi.HouseName != "Maxicambios" || !maxi.QuotedAt.Equal(time.UnixMilli(1764857560000)) {
		t.Fatalf("fecha en milisegundos mal leída: %+v", maxi)
	}
}

func TestParseCriptoYa(t *testing.T) {
	quotes, err := ParseCriptoYa(fixture(t, "criptoya_usdt.json"))
	if err != nil {
		t.Fatalf("ParseCriptoYa() error = %v", err)
	}
	if len(quotes) != 2 {
		t.Fatalf("len = %d, want 2", len(quotes))
	}
	okx := byHouse(quotes)["okexp2p|"]
	if okx.HouseName != "OKX P2P" || okx.Buy != 6375 || okx.Sell != 6510.5 || okx.Currency != "USDT" {
		t.Fatalf("OKX mal leído (debe usar totales con comisión): %+v", okx)
	}
}

func TestHouseKeyCruzaFuentes(t *testing.T) {
	cases := map[string]string{
		"cambioschaco":       "chaco",
		"Cambios Chaco":      "chaco",
		"CAMBIOS CHACO S.A.": "chaco",
		"maxicambios":        "maxi",
		"Maxicambios":        "maxi",
		"mydcambios":         "myd",
		"MyD Cambios":        "myd",
		"Cambios Alberdi":    "alberdi",
		"La Moneda":          "lamoneda",
		"La Moneda Cambios":  "lamoneda",
		"Fe Cambios S.A.":    "fe",
		"Banco BASA":         "basa",
		"Banco GNB":          "gnb",
		"gnbfusion":          "gnb",
		"Banco Familiar":     "familiar",
		"familiar":           "familiar",
		"EuroCambios":        "euro",
		"Banco Central del Paraguay (Cotización referencial)": "bcp",
	}
	for in, want := range cases {
		if got := HouseKey(in); got != want {
			t.Errorf("HouseKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildBoard(t *testing.T) {
	dolarpy, _ := ParseDolarPy(fixture(t, "dolarpy.json"))
	volpe, _ := ParseVolpe(fixture(t, "volpe_usd.json"), "USD")
	quotes := append(dolarpy, volpe...)
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	board := BuildBoard("USD", quotes, now)

	if len(board.References) != 2 {
		t.Fatalf("referencias = %d, want 2 (BCP y DNIT)", len(board.References))
	}
	for _, row := range board.Houses {
		if row.House == "bcp" || row.House == "set" {
			t.Fatal("las referencias no van en la pizarra de casas")
		}
	}
	rows := map[string]BoardRow{}
	for _, row := range board.Houses {
		if _, dup := rows[row.House]; dup {
			t.Fatalf("casa duplicada entre fuentes: %s", row.House)
		}
		rows[row.House] = row
	}
	// Chaco está en las dos fuentes: DolarPy (14:20 UTC) es más reciente que
	// Volpe (14:12 UTC), así que gana DolarPy y Volpe queda de respaldo.
	chaco := rows["chaco"]
	if chaco.Source != SourceDolarPy || chaco.AltSource != SourceVolpe {
		t.Fatalf("Chaco debía venir de DolarPy con Volpe de respaldo: %+v", chaco)
	}
	if board.BestBuy == nil || board.BestBuy.House != "maxi" || board.BestBuy.Buy != 6280 {
		t.Fatalf("mejor compra = %+v, want Maxicambios 6.280", board.BestBuy)
	}
	if board.BestSell == nil || board.BestSell.House != "bonanza" || board.BestSell.Sell != 6330 {
		t.Fatalf("mejor venta = %+v, want Bonanza 6.330", board.BestSell)
	}
	if board.Houses[0].House != "bonanza" || !board.Houses[0].BestSell {
		t.Fatalf("la pizarra se ordena por venta: primero %+v", board.Houses[0])
	}
	if board.Stale {
		t.Fatal("con datos de 40 minutos la pizarra no está vieja")
	}

	// Cuatro horas después DolarPy queda viejo; si Volpe tiene un dato fresco
	// de Chaco, pasa a ser la fuente principal (respaldo).
	later := now.Add(4 * time.Hour)
	fresh := []storage.ExchangeQuote{{
		Source: SourceVolpe, House: "chaco", HouseName: "Cambios Chaco", Branch: "Casa Central",
		Currency: "USD", Buy: 6290, Sell: 6360, QuotedAt: later.Add(-10 * time.Minute),
	}}
	board = BuildBoard("USD", append(dolarpy, fresh...), later)
	for _, row := range board.Houses {
		if row.House == "chaco" {
			if row.Source != SourceVolpe || row.Stale || row.AltSource != SourceDolarPy {
				t.Fatalf("respaldo Volpe no aplicado: %+v", row)
			}
			if !row.BestBuy || !row.BestSell {
				t.Fatalf("única casa fresca: debía ser mejor compra y venta: %+v", row)
			}
		} else if !row.Stale {
			t.Fatalf("%s debía figurar como dato viejo", row.House)
		}
	}
	if board.Houses[0].House != "chaco" {
		t.Fatal("los datos frescos van primero")
	}
}

func TestBuildBoardSucursalDeMenorVenta(t *testing.T) {
	volpe, _ := ParseVolpe(fixture(t, "volpe_usd.json"), "USD")
	board := BuildBoard("USD", volpe, time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC))
	for _, row := range board.Houses {
		if row.House == "chaco" {
			if row.Branch != "Casa Central" || row.Branches != 2 || row.Sell != 6348 {
				t.Fatalf("Chaco debía mostrar Casa Central (venta menor) de 2 sucursales: %+v", row)
			}
			return
		}
	}
	t.Fatal("falta Chaco")
}

func TestBuildBoardVacio(t *testing.T) {
	board := BuildBoard("BRL", nil, time.Now())
	if board.BestBuy != nil || board.BestSell != nil || len(board.Houses) != 0 || board.Stale {
		t.Fatalf("pizarra vacía inesperada: %+v", board)
	}
}

func TestClientesUsanRutasDocumentadas(t *testing.T) {
	paths := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths[r.URL.Path] = r.URL.RawQuery
		switch r.URL.Path {
		case "/v2/rates":
			w.Write(fixture(t, "bcp_latest.json"))
		case "/api/1.0/":
			w.Write(fixture(t, "dolarpy.json"))
		case "/api/exchange/USD":
			w.Write(fixture(t, "volpe_usd.json"))
		case "/api/usdt/pyg/0.1":
			w.Write(fixture(t, "criptoya_usdt.json"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	if _, err := NewBCPClient(server.URL+"/v2").Rates(ctx, "2025-11-01"); err != nil {
		t.Fatalf("BCP: %v", err)
	}
	if q := paths["/v2/rates"]; q != "base=PYG&from=2025-11-01&providers=BCP" {
		t.Fatalf("consulta BCP = %q", q)
	}
	if _, err := NewDolarPyClient(server.URL + "/api/1.0").Quotes(ctx); err != nil {
		t.Fatalf("DolarPy: %v", err)
	}
	if _, err := NewVolpeClient(server.URL+"/api").Quotes(ctx, "usd"); err != nil {
		t.Fatalf("Volpe: %v", err)
	}
	if _, err := NewCriptoYaClient(server.URL + "/api").Quotes(ctx); err != nil {
		t.Fatalf("CriptoYa: %v", err)
	}
	if _, err := NewVolpeClient(server.URL+"/api").Quotes(ctx, "XYZ"); err == nil {
		t.Fatal("se esperaba error con HTTP 404")
	}
}

// Respuestas reales guardadas el 19/12/2026 (sábado: DolarPy no actualiza los
// fines de semana y Volpe sí, así que Volpe hace de respaldo).
func TestBoardConRespuestasReales(t *testing.T) {
	rates, err := ParseBCPRates(fixture(t, "live_bcp_2026-12-19.json"), time.Now())
	if err != nil || len(rates) < 20 {
		t.Fatalf("BCP real: %d tasas, %v", len(rates), err)
	}
	dolarpy, err := ParseDolarPy(fixture(t, "live_dolarpy_2026-12-19.json"))
	if err != nil {
		t.Fatalf("DolarPy real: %v", err)
	}
	volpe, err := ParseVolpe(fixture(t, "live_volpe_usd_2026-12-19.json"), "USD")
	if err != nil {
		t.Fatalf("Volpe real: %v", err)
	}
	if _, err := ParseCriptoYa(fixture(t, "live_criptoya_usdt_2026-12-19.json")); err != nil {
		t.Fatalf("CriptoYa real: %v", err)
	}
	now := time.Date(2026, 12, 19, 21, 40, 0, 0, time.UTC)
	board := BuildBoard("USD", append(dolarpy, volpe...), now)
	seen := map[string]bool{}
	for _, row := range board.Houses {
		if row.House == "bcp" || row.House == "set" {
			t.Fatalf("referencia en la pizarra: %+v", row)
		}
		if seen[row.House] {
			t.Fatalf("casa duplicada entre fuentes: %s", row.House)
		}
		seen[row.House] = true
	}
	for _, house := range []string{"gnb", "familiar", "chaco", "maxi"} {
		if !seen[house] {
			t.Errorf("falta %s", house)
		}
	}
	if board.BestBuy == nil || board.BestBuy.Stale || board.BestSell == nil || board.BestSell.Stale {
		t.Fatalf("mejores precios deben salir de datos frescos: %+v %+v", board.BestBuy, board.BestSell)
	}
}
