package notify

import (
	"errors"
	"html"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Notice es un aviso armado una sola vez, igual para todos los canales. Cada
// canal lo traduce a su formato con su plantilla: PushPayload para Web Push y
// TelegramHTML para Telegram. Así un canal nuevo (correo, WhatsApp) solo suma
// una plantilla y un emisor, sin tocar cómo se decide ni cómo se redacta.
type Notice struct {
	// Title dice qué pasó, en una línea: «Bitcoin superó $100.000,00».
	Title string
	// Detail es el valor de ahora y dónde: «Ahora $100.123,46 en Cambios Chaco».
	Detail string
	// Source nombra la fuente del dato (siempre visible, regla del proyecto).
	Source string
	// Path es la página de la app que abre el aviso, relativa: «/moneda/bitcoin».
	Path string
	// Tag agrupa los avisos de una misma alerta: el nuevo reemplaza al anterior.
	Tag string
}

// Disclaimer cierra todos los avisos, como el pie de la app.
const Disclaimer = "Datos informativos, no asesoramiento financiero."

// Límites de las plantillas. Los textos de Hadouken son cortos; los límites
// solo evitan que un nombre raro de un activo rompa un canal.
const (
	MaxTitleRunes  = 120
	MaxDetailRunes = 240
	MaxSourceRunes = 60
	// MaxPushPayload es el tope del JSON que viaja cifrado. RFC 8030 § 7.2 pide
	// a los servicios de push aceptar al menos 4096 bytes de cuerpo cifrado; el
	// cifrado suma 103 bytes (cabecera de 86, delimitador y etiqueta de 16).
	MaxPushPayload = 3993
	// MaxTelegramText es el largo máximo de sendMessage (Bot API: 1 a 4096
	// caracteres después de interpretar las entidades).
	MaxTelegramText = 4096
)

// ErrEmptyNotice indica un aviso sin título.
var ErrEmptyNotice = errors.New("el aviso no tiene título")

// Normalize recorta espacios, une líneas y aplica los límites. Las plantillas
// la llaman antes de renderizar, así todos los canales ven el mismo texto.
func (n Notice) Normalize() (Notice, error) {
	n.Title = clip(oneLine(n.Title), MaxTitleRunes)
	n.Detail = clip(oneLine(n.Detail), MaxDetailRunes)
	n.Source = clip(oneLine(n.Source), MaxSourceRunes)
	n.Path = strings.TrimSpace(n.Path)
	if n.Path != "" && (!strings.HasPrefix(n.Path, "/") || strings.HasPrefix(n.Path, "//")) {
		// Solo rutas de la propia app: un aviso nunca abre otro sitio.
		n.Path = ""
	}
	n.Tag = clip(strings.TrimSpace(n.Tag), 64)
	if n.Title == "" {
		return n, ErrEmptyNotice
	}
	return n, nil
}

// Body es el texto plano bajo el título: detalle, fuente y aviso legal. Es el
// que queda en el historial (alert_events) y el que muestra la notificación.
func (n Notice) Body() string {
	parts := make([]string, 0, 2)
	if n.Detail != "" {
		parts = append(parts, n.Detail)
	}
	if n.Source != "" {
		parts = append(parts, n.Source)
	}
	body := strings.Join(parts, " · ")
	if body != "" {
		body += ". "
	}
	return body + Disclaimer
}

// PushPayload es la plantilla de Web Push: el JSON que lee el service worker
// (frontend/public/sw.js) para mostrar la notificación del sistema.
func PushPayload(n Notice) (Message, error) {
	n, err := n.Normalize()
	if err != nil {
		return Message{}, err
	}
	return Message{Title: n.Title, Body: n.Body(), URL: n.Path, Tag: n.Tag}, nil
}

// oneLine une las líneas y junta espacios repetidos. No usa strings.Fields
// porque ese corta también en el espacio duro (U+00A0) que va entre el número
// y la unidad: «₲ 6.880» tiene que llegar igual a todos los canales.
func oneLine(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '\v' || r == '\f'
	}), " ")
}

// clip corta en max caracteres (no bytes) y marca el corte con «…».
func clip(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:max-1])) + "…"
}

// TelegramHTML es la plantilla de Telegram, con parse_mode HTML: título en
// negrita, detalle, fuente con el aviso legal y el enlace a la app si hay
// PUBLIC_BASE_URL. Todo texto va escapado (solo <, > y &, como pide la Bot API).
func TelegramHTML(n Notice, publicURL string) (string, error) {
	n, err := n.Normalize()
	if err != nil {
		return "", err
	}
	lines := []string{"<b>" + escapeTelegram(n.Title) + "</b>"}
	if n.Detail != "" {
		lines = append(lines, escapeTelegram(n.Detail))
	}
	footer := Disclaimer
	if n.Source != "" {
		footer = "Fuente: " + n.Source + ". " + Disclaimer
	}
	lines = append(lines, "<i>"+escapeTelegram(footer)+"</i>")
	if base := strings.TrimRight(publicURL, "/"); base != "" && n.Path != "" {
		lines = append(lines, `<a href="`+html.EscapeString(base+n.Path)+`">Ver en Hadouken</a>`)
	}
	text := strings.Join(lines, "\n")
	if TelegramLength(text) > MaxTelegramText {
		return "", errors.New("el aviso es demasiado largo para Telegram")
	}
	return text, nil
}

// escapeTelegram escapa solo lo que pide la Bot API; html.EscapeString
// también cambia comillas y apóstrofos, que en el texto no hace falta.
func escapeTelegram(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

// TelegramLength cuenta como Telegram: unidades UTF-16 del texto ya sin
// etiquetas ni entidades HTML.
func TelegramLength(htmlText string) int {
	plain := html.UnescapeString(tagRe.ReplaceAllString(htmlText, ""))
	return len(utf16.Encode([]rune(plain)))
}

var tagRe = regexp.MustCompile(`<[^>]*>`)
