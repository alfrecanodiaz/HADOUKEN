package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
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
	handler := New(nil, nil, nil, false)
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
