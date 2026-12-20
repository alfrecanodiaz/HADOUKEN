package notify_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"agente-hadoken/backend/internal/notify"
)

func sampleNotice() notify.Notice {
	return notify.Notice{
		Title: "Dólar en casas (mejor venta) bajó de ₲\u00a06.900", Detail: "Ahora ₲\u00a06.890 en Maxicambios",
		Source: "DolarPy", Path: "/#divisas", Tag: "alerta-12",
	}
}

func TestNoticeNormalizeAndBody(t *testing.T) {
	n, err := notify.Notice{Title: "  Bitcoin\nsuperó   $100.000,00 ", Detail: "Ahora\t$1", Source: "CoinGecko", Path: "https://otro.sitio/x"}.Normalize()
	if err != nil || n.Title != "Bitcoin superó $100.000,00" || n.Detail != "Ahora $1" || n.Path != "" {
		t.Fatalf("Normalize() = %+v, %v", n, err)
	}
	if _, err := (notify.Notice{Title: " \n "}).Normalize(); err == nil {
		t.Fatal("un aviso sin título es un error")
	}
	if n, _ := (notify.Notice{Title: "x", Path: "//evil.example"}).Normalize(); n.Path != "" {
		t.Fatalf("una ruta de otro sitio se descarta: %q", n.Path)
	}
	long, _ := notify.Notice{Title: strings.Repeat("á", 500)}.Normalize()
	if utf8.RuneCountInString(long.Title) != notify.MaxTitleRunes || !strings.HasSuffix(long.Title, "…") {
		t.Fatalf("título largo = %d caracteres", utf8.RuneCountInString(long.Title))
	}
	n, _ = sampleNotice().Normalize()
	if n.Title != sampleNotice().Title {
		t.Fatalf("el espacio duro entre número y unidad se conserva: %q", n.Title)
	}
	if got := n.Body(); got != "Ahora ₲\u00a06.890 en Maxicambios · DolarPy. Datos informativos, no asesoramiento financiero." {
		t.Fatalf("Body() = %q", got)
	}
	if got := (notify.Notice{Title: "x"}).Body(); got != notify.Disclaimer {
		t.Fatalf("sin detalle queda el aviso legal: %q", got)
	}
}

func TestPushPayloadTemplate(t *testing.T) {
	payload, err := notify.PushPayload(sampleNotice())
	if err != nil {
		t.Fatal(err)
	}
	if payload.Title != sampleNotice().Title || payload.URL != "/#divisas" || payload.Tag != "alerta-12" || !strings.HasSuffix(payload.Body, notify.Disclaimer) {
		t.Fatalf("PushPayload() = %+v", payload)
	}
	// El peor caso (todos los campos al tope, con caracteres de 3 bytes) entra en Web Push.
	worst := notify.Notice{Title: strings.Repeat("€", 999), Detail: strings.Repeat("€", 999), Source: strings.Repeat("€", 999), Path: "/" + strings.Repeat("a", 200), Tag: strings.Repeat("t", 99)}
	payload, _ = notify.PushPayload(worst)
	raw, _ := json.Marshal(payload)
	if len(raw) > notify.MaxPushPayload {
		t.Fatalf("el peor caso ocupa %d bytes, más que %d", len(raw), notify.MaxPushPayload)
	}
}

func TestPushTopic(t *testing.T) {
	cases := map[string]string{
		"alerta-12":             "alerta-12",
		"alerta prueba/ñ":       "alertaprueba",
		"":                      "",
		strings.Repeat("a", 40): strings.Repeat("a", 32),
		"alerta_1-2.3":          "alerta_1-23",
	}
	for tag, want := range cases {
		if got := notify.PushTopic(tag); got != want {
			t.Errorf("PushTopic(%q) = %q, quería %q", tag, got, want)
		}
	}
}
