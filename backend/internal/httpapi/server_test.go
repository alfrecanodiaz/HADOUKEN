package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"agente-hadoken/backend/internal/storage"
)

func TestSPAHandlerServesIndexForAppRoutes(t *testing.T) {
	files := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html><app-root></app-root>")},
		"main-ABC123.js":    {Data: []byte("console.log(1)")},
		"media/inter.woff2": {Data: []byte("font")},
	}
	handler := securityHeaders(spaHandler(files))
	cases := []struct {
		path, wantType string
		wantStatus     int
		wantIndex      bool
	}{
		{"/", "text/html", http.StatusOK, true},
		{"/moneda/bitcoin", "text/html", http.StatusOK, true},
		{"/moneda/bitcoin/", "text/html", http.StatusOK, true},
		{"/main-ABC123.js", "text/javascript", http.StatusOK, false},
		{"/media/inter.woff2", "font/woff2", http.StatusOK, false},
		{"/main-VIEJO.js", "text/plain", http.StatusNotFound, false},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.wantStatus {
			t.Errorf("%s: estado = %d, quería %d", tc.path, rec.Code, tc.wantStatus)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tc.wantType) {
			t.Errorf("%s: Content-Type = %q, quería %q", tc.path, got, tc.wantType)
		}
		if gotIndex := strings.Contains(rec.Body.String(), "<app-root>"); gotIndex != tc.wantIndex {
			t.Errorf("%s: sirvió index = %v, quería %v", tc.path, gotIndex, tc.wantIndex)
		}
		if tc.wantIndex && rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: index.html debe ir sin caché", tc.path)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
			t.Errorf("%s: falta la CSP, llegó %q", tc.path, csp)
		}
	}
}

func TestSPAHandlerWithoutBuild(t *testing.T) {
	rec := httptest.NewRecorder()
	spaHandler(fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/moneda/bitcoin", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("estado = %d, quería 503", rec.Code)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	handler := New(nil, nil, nil, false, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/no-existe", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("estado = %d, quería 404", rec.Code)
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("Content-Type = %q, quería JSON", rec.Header().Get("Content-Type"))
	}
}

func TestThinPointsKeepsEnds(t *testing.T) {
	points := make([]int, 10000)
	for i := range points {
		points[i] = i
	}
	got := thinPoints(points, 400)
	if len(got) != 400 || got[0] != 0 || got[len(got)-1] != 9999 {
		t.Fatalf("thinPoints: %d puntos, primero %d, último %d", len(got), got[0], got[len(got)-1])
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("thinPoints debe conservar el orden: %d tras %d", got[i], got[i-1])
		}
	}
	if short := thinPoints(points[:5], 400); len(short) != 5 {
		t.Fatalf("una serie corta no se toca: %d", len(short))
	}
}

func TestThinByTimeRepartePorTiempo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	points := []storage.PricePoint{}
	for d := 365; d > 90; d-- { // diarios
		points = append(points, storage.PricePoint{At: now.AddDate(0, 0, -d), Price: 1})
	}
	for m := 24 * 60; m >= 0; m-- { // minutos del último día
		points = append(points, storage.PricePoint{At: now.Add(-time.Duration(m) * time.Minute), Price: 2})
	}
	got := thinByTime(points, 400)
	if len(got) > 401 || !got[0].At.Equal(points[0].At) || !got[len(got)-1].At.Equal(now) {
		t.Fatalf("thinByTime: %d puntos, de %v a %v", len(got), got[0].At, got[len(got)-1].At)
	}
	lastDay := 0
	for _, point := range got {
		if point.Price == 2 {
			lastDay++
		}
	}
	// El último día es 1/365 del período: le tocan unos pocos puntos, no cientos.
	if lastDay > 5 {
		t.Fatalf("el último día ocupa %d puntos de %d", lastDay, len(got))
	}
}

func TestValidTx(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	ok, msg := validTx(" bitcoin ", "buy", 0.5, 90000, "", "2026-12-19T10:00:00-03:00", " nota ", now)
	if msg != "" || ok.Currency != "USD" || ok.AssetID != "bitcoin" || ok.Note != "nota" || !ok.ExecutedAt.Equal(time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("validTx() = %+v, %q", ok, msg)
	}
	pyg, msg := validTx("tether", "buy", 500, 7300, "pyg", "2026-12-19T10:00:00Z", "", now)
	if msg != "" || pyg.Currency != "PYG" || pyg.Price != 7300 {
		t.Fatalf("validTx(PYG) = %+v, %q", pyg, msg)
	}
	if _, msg := validTx("tether", "buy", 1, 1, "EUR", "2026-12-19T10:00:00Z", "", now); msg == "" {
		t.Error("validTx() aceptó una moneda que no es USD ni PYG")
	}
	cases := []struct {
		asset, side string
		qty, price  float64
		at, note    string
	}{
		{"", "buy", 1, 1, "2026-12-19T10:00:00Z", ""},
		{"bitcoin", "hold", 1, 1, "2026-12-19T10:00:00Z", ""},
		{"bitcoin", "buy", 0, 1, "2026-12-19T10:00:00Z", ""},
		{"bitcoin", "buy", 1, -1, "2026-12-19T10:00:00Z", ""},
		{"bitcoin", "buy", 1, 1, "19/12/2026", ""},
		{"bitcoin", "buy", 1, 1, "2026-12-21T10:00:00Z", ""},
		{"bitcoin", "buy", 1, 1, "2008-01-01T00:00:00Z", ""},
		{"bitcoin", "buy", 1, 1, "2026-12-19T10:00:00Z", strings.Repeat("ñ", 141)},
	}
	for i, c := range cases {
		if _, msg := validTx(c.asset, c.side, c.qty, c.price, "USD", c.at, c.note, now); msg == "" {
			t.Errorf("caso %d: validTx() aceptó datos inválidos", i)
		}
	}
}
