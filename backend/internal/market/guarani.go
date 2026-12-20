package market

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // la imagen Alpine no trae zonas horarias: DolarPy informa hora de Asunción

	"agente-hadoken/backend/internal/storage"
)

// Fuentes de las pizarras de casas de cambio (columna exchange_quotes.source).
const (
	SourceDolarPy  = "dolarpy"
	SourceVolpe    = "volpe"
	SourceCriptoYa = "criptoya"
)

const maxBody = 2 << 20

var asuncion = mustLocation("America/Asuncion")

// Asuncion es la zona horaria de Paraguay, en la que el BCP fecha sus tasas.
func Asuncion() *time.Location { return asuncion }

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.FixedZone("PYT", -3*3600)
	}
	return loc
}

// getBody hace un GET con timeout corto y devuelve el cuerpo (limitado a 2 MB).
func getBody(ctx context.Context, client *http.Client, endpoint, name string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("crear solicitud %s: %w", name, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "hadouken/1.0 (+tablero de mercado)")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("consultar %s: %w", name, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s respondió HTTP %d", name, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("leer respuesta de %s: %w", name, err)
	}
	return body, nil
}

// flexNumber acepta números JSON o cadenas («6.312,61», «6312.61»); 0 si no hay dato.
type flexNumber float64

func (n *flexNumber) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*n = 0
		return nil
	}
	if data[0] == '"' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		text = strings.TrimSpace(text)
		if strings.Contains(text, ",") {
			text = strings.ReplaceAll(text, ".", "")
			text = strings.ReplaceAll(text, ",", ".")
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			*n = 0
			return nil
		}
		*n = flexNumber(value)
		return nil
	}
	var value float64
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*n = flexNumber(value)
	return nil
}

// flexTime acepta milisegundos Unix o fechas ISO 8601 (Spring/Jackson).
type flexTime time.Time

func (t *flexTime) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if data[0] != '"' {
		millis, err := strconv.ParseInt(string(data), 10, 64)
		if err != nil {
			return nil
		}
		*t = flexTime(time.UnixMilli(millis).UTC())
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000-0700", "2006-01-02T15:04:05.000Z0700", "2006-01-02T15:04:05"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			*t = flexTime(parsed.UTC())
			return nil
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// BCP vía Frankfurter v2

// BCPClient lee el tipo de cambio referencial del Banco Central del Paraguay
// publicado por Frankfurter v2 (proveedor BCP, sin clave).
type BCPClient struct {
	baseURL string
	client  *http.Client
}

func NewBCPClient(baseURL string) *BCPClient {
	return &BCPClient{baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: 20 * time.Second}}
}

// Rates consulta las tasas del BCP. Sin from devuelve el último día publicado;
// con from (YYYY-MM-DD) devuelve la serie diaria hasta hoy.
func (c *BCPClient) Rates(ctx context.Context, from string) ([]storage.FXRate, error) {
	endpoint, err := url.Parse(c.baseURL + "/rates")
	if err != nil {
		return nil, fmt.Errorf("URL Frankfurter v2 inválida")
	}
	query := endpoint.Query()
	query.Set("base", "PYG")
	query.Set("providers", storage.ProviderBCP)
	if from != "" {
		query.Set("from", from)
	}
	endpoint.RawQuery = query.Encode()
	body, err := getBody(ctx, c.client, endpoint.String(), "Frankfurter (BCP)")
	if err != nil {
		return nil, err
	}
	return ParseBCPRates(body, time.Now().UTC())
}

// ParseBCPRates interpreta la respuesta de /v2/rates?base=PYG&providers=BCP
// (lista de {date, base, quote, rate}, rate = unidades de quote por guaraní) y
// la guarda invertida: guaraníes por unidad de cada moneda (base = moneda,
// currency = PYG), que es como la publica el BCP y como se lee en Paraguay.
func ParseBCPRates(body []byte, updatedAt time.Time) ([]storage.FXRate, error) {
	var data []struct {
		Date  string  `json:"date"`
		Base  string  `json:"base"`
		Quote string  `json:"quote"`
		Rate  float64 `json:"rate"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("decodificar respuesta de Frankfurter (BCP): %w", err)
	}
	rates := make([]storage.FXRate, 0, len(data))
	for _, item := range data {
		quote := strings.ToUpper(strings.TrimSpace(item.Quote))
		if item.Rate <= 0 || quote == "" || quote == "PYG" || len(item.Date) != 10 {
			continue
		}
		perUnit := 1 / item.Rate
		if strings.ToUpper(item.Base) != "PYG" {
			// Por si la API cambia de convención: quote PYG por unidad de base.
			continue
		}
		rates = append(rates, storage.FXRate{
			Provider:  storage.ProviderBCP,
			Base:      quote,
			Currency:  "PYG",
			Rate:      math.Round(perUnit*10000) / 10000,
			RateDate:  item.Date,
			UpdatedAt: updatedAt,
		})
	}
	if len(rates) == 0 {
		return nil, fmt.Errorf("Frankfurter (BCP) devolvió una respuesta vacía")
	}
	return rates, nil
}

// ---------------------------------------------------------------------------
// DolarPy

// DolarPyClient lee https://dolar.melizeche.com/api/1.0/ (dólar en casas,
// bancos, BCP y DNIT; código Apache-2.0).
type DolarPyClient struct {
	baseURL string
	client  *http.Client
}

func NewDolarPyClient(baseURL string) *DolarPyClient {
	return &DolarPyClient{baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: 15 * time.Second}}
}

func (c *DolarPyClient) Quotes(ctx context.Context) ([]storage.ExchangeQuote, error) {
	body, err := getBody(ctx, c.client, c.baseURL+"/", "DolarPy")
	if err != nil {
		return nil, err
	}
	return ParseDolarPy(body)
}

// Nombres para mostrar de las claves de DolarPy. bcp y set son referencias
// oficiales (no casas): la pizarra las separa.
var dolarPyNames = map[string]string{
	"bcp":            "BCP (referencial)",
	"set":            "DNIT (ex SET)",
	"cambiosalberdi": "Cambios Alberdi",
	"cambioschaco":   "Cambios Chaco",
	"maxicambios":    "Maxicambios",
	"mydcambios":     "MyD Cambios",
	"eurocambios":    "Eurocambios",
	"familiar":       "Banco Familiar",
	"gnbfusion":      "Banco GNB",
	"mundialcambios": "Mundial Cambios",
	"bonanza":        "Bonanza Cambios",
	"lamoneda":       "La Moneda",
	"continental":    "Banco Continental",
	"interfisa":      "Interfisa",
	"amambay":        "Banco Basa",
}

// ParseDolarPy interpreta {dolarpy: {clave: {compra, venta}}, updated} donde
// updated es la hora local de Asunción sin zona. Las casas con 0 (falló la
// lectura en origen) se descartan.
func ParseDolarPy(body []byte) ([]storage.ExchangeQuote, error) {
	var data struct {
		DolarPy map[string]struct {
			Compra flexNumber `json:"compra"`
			Venta  flexNumber `json:"venta"`
		} `json:"dolarpy"`
		Updated string `json:"updated"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("decodificar respuesta de DolarPy: %w", err)
	}
	quotedAt, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(data.Updated), asuncion)
	if err != nil {
		quotedAt = time.Time{}
	}
	quotes := make([]storage.ExchangeQuote, 0, len(data.DolarPy))
	for key, value := range data.DolarPy {
		buy, sell := float64(value.Compra), float64(value.Venta)
		if buy <= 0 && sell <= 0 {
			continue
		}
		name := dolarPyNames[key]
		if name == "" {
			name = key
		}
		quotes = append(quotes, storage.ExchangeQuote{
			Source:    SourceDolarPy,
			House:     HouseKey(key),
			HouseName: name,
			Currency:  "USD",
			Buy:       buy,
			Sell:      sell,
			QuotedAt:  quotedAt.UTC(),
		})
	}
	if len(quotes) == 0 {
		return nil, fmt.Errorf("DolarPy devolvió una respuesta vacía")
	}
	sortQuotes(quotes)
	return quotes, nil
}

// ---------------------------------------------------------------------------
// Volpe

// VolpeClient lee https://cotizaciones.volpe.com.py/api/exchange/{moneda}
// (compra y venta por sucursal; código MIT; actualiza cada 10 min).
type VolpeClient struct {
	baseURL string
	client  *http.Client
}

func NewVolpeClient(baseURL string) *VolpeClient {
	return &VolpeClient{baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: 15 * time.Second}}
}

func (c *VolpeClient) Quotes(ctx context.Context, currency string) ([]storage.ExchangeQuote, error) {
	body, err := getBody(ctx, c.client, c.baseURL+"/exchange/"+url.PathEscape(strings.ToUpper(currency)), "Volpe")
	if err != nil {
		return nil, err
	}
	return ParseVolpe(body, currency)
}

// ParseVolpe interpreta {firstQueryResult, lastQueryResult, count, data: [{
// place: {code, name}, branch: {name, …} | null, queryDate, purchasePrice, salePrice}]}.
func ParseVolpe(body []byte, currency string) ([]storage.ExchangeQuote, error) {
	var data struct {
		Data []struct {
			Place struct {
				Code string `json:"code"`
				Name string `json:"name"`
			} `json:"place"`
			Branch *struct {
				Name string `json:"name"`
			} `json:"branch"`
			QueryDate     flexTime   `json:"queryDate"`
			PurchasePrice flexNumber `json:"purchasePrice"`
			SalePrice     flexNumber `json:"salePrice"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("decodificar respuesta de Volpe: %w", err)
	}
	quotes := make([]storage.ExchangeQuote, 0, len(data.Data))
	seen := map[string]bool{}
	for _, item := range data.Data {
		buy, sell := float64(item.PurchasePrice), float64(item.SalePrice)
		name := strings.TrimSpace(item.Place.Name)
		if (buy <= 0 && sell <= 0) || name == "" {
			continue
		}
		branch := ""
		if item.Branch != nil {
			branch = strings.TrimSpace(item.Branch.Name)
		}
		house := HouseKey(name)
		if house == "" {
			house = HouseKey(item.Place.Code)
		}
		if house == "bcp" {
			name = "BCP (referencial)"
		}
		key := house + "|" + branch
		if seen[key] {
			continue
		}
		seen[key] = true
		quotes = append(quotes, storage.ExchangeQuote{
			Source:    SourceVolpe,
			House:     house,
			HouseName: name,
			Branch:    branch,
			Currency:  strings.ToUpper(currency),
			Buy:       buy,
			Sell:      sell,
			QuotedAt:  time.Time(item.QueryDate),
		})
	}
	if len(quotes) == 0 {
		return nil, fmt.Errorf("Volpe no devolvió cotizaciones de %s", strings.ToUpper(currency))
	}
	sortQuotes(quotes)
	return quotes, nil
}

// ---------------------------------------------------------------------------
// CriptoYa

// CriptoYaClient lee el precio del USDT en guaraníes por exchange P2P
// (https://criptoya.com/api/usdt/pyg/0.1).
type CriptoYaClient struct {
	baseURL string
	client  *http.Client
}

func NewCriptoYaClient(baseURL string) *CriptoYaClient {
	return &CriptoYaClient{baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: 15 * time.Second}}
}

func (c *CriptoYaClient) Quotes(ctx context.Context) ([]storage.ExchangeQuote, error) {
	body, err := getBody(ctx, c.client, c.baseURL+"/usdt/pyg/0.1", "CriptoYa")
	if err != nil {
		return nil, err
	}
	return ParseCriptoYa(body)
}

var criptoYaNames = map[string]string{
	"binancep2p":   "Binance P2P",
	"okexp2p":      "OKX P2P",
	"bybitp2p":     "Bybit P2P",
	"eldoradop2p":  "El Dorado P2P",
	"bitgetp2p":    "Bitget P2P",
	"kucoinp2p":    "KuCoin P2P",
	"huobip2p":     "HTX P2P",
	"mexcp2p":      "MEXC P2P",
	"lemoncashp2p": "Lemon P2P",
}

// ParseCriptoYa interpreta {exchange: {ask, totalAsk, bid, totalBid, time}}.
// Se usan los totales (con comisiones) cuando vienen: totalBid es lo que te
// pagan por un USDT (compra de la casa) y totalAsk lo que te cobran (venta).
func ParseCriptoYa(body []byte) ([]storage.ExchangeQuote, error) {
	var data map[string]struct {
		Ask      flexNumber `json:"ask"`
		TotalAsk flexNumber `json:"totalAsk"`
		Bid      flexNumber `json:"bid"`
		TotalBid flexNumber `json:"totalBid"`
		Time     int64      `json:"time"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("decodificar respuesta de CriptoYa: %w", err)
	}
	quotes := make([]storage.ExchangeQuote, 0, len(data))
	for key, item := range data {
		buy, sell := float64(item.TotalBid), float64(item.TotalAsk)
		if buy <= 0 {
			buy = float64(item.Bid)
		}
		if sell <= 0 {
			sell = float64(item.Ask)
		}
		if buy <= 0 || sell <= 0 {
			continue
		}
		name := criptoYaNames[key]
		if name == "" {
			name = key
		}
		var quotedAt time.Time
		if item.Time > 0 {
			quotedAt = time.Unix(item.Time, 0).UTC()
		}
		quotes = append(quotes, storage.ExchangeQuote{
			Source: SourceCriptoYa, House: HouseKey(key), HouseName: name, Currency: "USDT",
			Buy: buy, Sell: sell, QuotedAt: quotedAt,
		})
	}
	if len(quotes) == 0 {
		return nil, fmt.Errorf("CriptoYa devolvió una respuesta vacía")
	}
	sortQuotes(quotes)
	return quotes, nil
}

// ---------------------------------------------------------------------------

// houseAliases unifica claves que cada fuente escribe distinto (verificado
// en vivo el 19/12/2026: DolarPy «gnbfusion» es «Banco GNB» en Volpe).
var houseAliases = map[string]string{
	"gnbfusion": "gnb",
	"amambay":   "basa",
}

// HouseKey normaliza el nombre de una casa para cruzar fuentes: «Cambios
// Chaco», «cambioschaco» y «CAMBIOS CHACO S.A.» dan «chaco»; «Banco GNB» y
// «gnbfusion» dan «gnb». El BCP (también publicado por Volpe) da «bcp».
func HouseKey(name string) string {
	replacer := strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ñ", "n", "ü", "u")
	words := strings.FieldsFunc(replacer.Replace(strings.ToLower(name)), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.')
	})
	var b strings.Builder
	for _, word := range words {
		// Razón social («S.A.», «SAE») fuera, sin tocar nombres que terminan en «sa» (BASA).
		switch strings.ReplaceAll(word, ".", "") {
		case "sa", "sae", "srl":
			continue
		}
		b.WriteString(strings.ReplaceAll(word, ".", ""))
	}
	key := b.String()
	if strings.HasPrefix(key, "bancocentraldelparaguay") {
		return "bcp"
	}
	for _, prefix := range []string{"banco", "cambios", "cambio", "casade"} {
		if strings.HasPrefix(key, prefix) && len(key) > len(prefix) {
			key = strings.TrimPrefix(key, prefix)
		}
	}
	for _, suffix := range []string{"cambios", "cambio"} {
		if strings.HasSuffix(key, suffix) && len(key) > len(suffix) {
			key = strings.TrimSuffix(key, suffix)
		}
	}
	if alias, ok := houseAliases[key]; ok {
		return alias
	}
	return key
}

func sortQuotes(quotes []storage.ExchangeQuote) {
	sort.Slice(quotes, func(i, j int) bool {
		if quotes[i].House != quotes[j].House {
			return quotes[i].House < quotes[j].House
		}
		return quotes[i].Branch < quotes[j].Branch
	})
}
