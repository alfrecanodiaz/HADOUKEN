package notifytest

import (
	"encoding/json"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"agente-hadoken/backend/internal/notify"
)

// SentMessage es un mensaje que el bot mandó a un chat.
type SentMessage struct {
	ChatID    int64  `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode,omitempty"`
	// Plain es el texto como lo ve la persona: sin etiquetas ni entidades.
	Plain string `json:"plain"`
}

// Telegram imita la Bot API (https://core.telegram.org/bots/api) en lo que usa
// Hadouken: getMe, getUpdates, sendMessage y deleteWebhook, con las mismas
// reglas y errores que documenta Telegram:
//
//   - token equivocado: 401 «Unauthorized»; método desconocido: 404.
//   - parámetros por query string, application/x-www-form-urlencoded o JSON.
//   - sendMessage: chat_id obligatorio; texto de 1 a 4096 caracteres (UTF-16,
//     después de interpretar las entidades); parse_mode HTML solo con las
//     etiquetas permitidas y <, >, & escapados; un chat que nunca le escribió
//     al bot da «chat not found»; un chat que lo bloqueó, 403.
//   - getUpdates: el offset confirma y descarta los updates anteriores; un
//     offset negativo toma los últimos; limit de 1 a 100; con webhook activo
//     da 409, y un segundo getUpdates simultáneo corta al primero con 409.
//   - Throttle simula el 429 con parameters.retry_after.
//
// Los mensajes de las personas se simulan con UserSays.
type Telegram struct {
	Token       string
	BotUsername string

	mu       sync.Mutex
	nextID   int64
	updates  []notify.TelegramUpdate
	sent     []SentMessage
	known    map[int64]bool
	blocked  map[int64]bool
	webhook  string
	throttle int
	pollGen  int
	wake     chan struct{}
}

// NewTelegram crea un bot simulado que acepta solo el token indicado.
func NewTelegram(token, botUsername string) *Telegram {
	return &Telegram{Token: token, BotUsername: botUsername, nextID: 1, known: map[int64]bool{}, blocked: map[int64]bool{}, wake: make(chan struct{})}
}

// UserSays simula que una persona le escribe al bot por privado. Desde ese
// momento el bot puede escribirle (antes, «chat not found»).
func (t *Telegram) UserSays(chatID int64, username, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	update := notify.TelegramUpdate{UpdateID: t.nextID}
	t.nextID++
	update.Message = &struct {
		Text string              `json:"text"`
		Chat notify.TelegramChat `json:"chat"`
	}{Text: text, Chat: notify.TelegramChat{ID: chatID, Type: "private", Username: username}}
	t.updates = append(t.updates, update)
	t.known[chatID] = true
	t.blocked[chatID] = false
	t.notify()
}

func (t *Telegram) notify() {
	close(t.wake)
	t.wake = make(chan struct{})
}

// Block simula que la persona bloqueó el bot: sendMessage responde 403.
func (t *Telegram) Block(chatID int64) {
	t.mu.Lock()
	t.blocked[chatID] = true
	t.mu.Unlock()
}

// SetWebhook simula un webhook configurado (getUpdates da 409 hasta deleteWebhook).
func (t *Telegram) SetWebhook(url string) {
	t.mu.Lock()
	t.webhook = url
	t.mu.Unlock()
}

// Throttle hace que las próximas n llamadas respondan 429 con retry_after 1.
func (t *Telegram) Throttle(n int) {
	t.mu.Lock()
	t.throttle = n
	t.mu.Unlock()
}

// Pending cuenta los updates que Telegram todavía guarda (sin confirmar).
func (t *Telegram) Pending() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.updates)
}

// Sent devuelve los mensajes que mandó el bot.
func (t *Telegram) Sent() []SentMessage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]SentMessage(nil), t.sent...)
}

func reply(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func fail(w http.ResponseWriter, code int, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": description})
}

// params junta los parámetros como los acepta la Bot API: query string,
// formulario o JSON. Todos quedan como texto, igual que los interpreta Telegram.
func params(r *http.Request) (map[string]string, bool) {
	out := map[string]string{}
	for k, v := range r.URL.Query() {
		out[k] = v[0]
	}
	if r.Method != http.MethodPost || r.ContentLength == 0 {
		return out, true
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	switch media {
	case "application/json":
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			return nil, false
		}
		for k, v := range decoded {
			switch value := v.(type) {
			case string:
				out[k] = value
			case float64:
				out[k] = strconv.FormatFloat(value, 'f', -1, 64)
			case bool:
				out[k] = strconv.FormatBool(value)
			case nil:
			default:
				raw, _ := json.Marshal(value)
				out[k] = string(raw)
			}
		}
	case "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, false
		}
		for k, v := range form {
			out[k] = v[0]
		}
	}
	return out, true
}

func (t *Telegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Control del simulador (pruebas manuales): POST /_sim/send y GET /_sim/messages.
	switch r.URL.Path {
	case "/_sim/send":
		var body struct {
			ChatID   int64  `json:"chat_id"`
			Username string `json:"username"`
			Text     string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ChatID == 0 {
			http.Error(w, "chat_id y text", http.StatusBadRequest)
			return
		}
		t.UserSays(body.ChatID, body.Username, body.Text)
		w.WriteHeader(http.StatusNoContent)
		return
	case "/_sim/messages":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(t.Sent())
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/bot"+t.Token+"/")
	if !ok {
		fail(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		fail(w, http.StatusBadRequest, "Bad Request: unsupported HTTP method")
		return
	}
	p, ok := params(r)
	if !ok {
		fail(w, http.StatusBadRequest, "Bad Request: can't parse request body")
		return
	}
	t.mu.Lock()
	throttled := t.throttle > 0
	if throttled {
		t.throttle--
	}
	t.mu.Unlock()
	if throttled {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 429,
			"description": "Too Many Requests: retry after 1", "parameters": map[string]int{"retry_after": 1}})
		return
	}
	switch strings.ToLower(rest) { // los nombres de método no distinguen mayúsculas
	case "getme":
		reply(w, map[string]any{"id": 1, "is_bot": true, "first_name": "Hadouken", "username": t.BotUsername})
	case "deletewebhook":
		t.mu.Lock()
		t.webhook = ""
		if p["drop_pending_updates"] == "true" {
			t.updates = nil
		}
		t.mu.Unlock()
		reply(w, true)
	case "getupdates":
		t.getUpdates(w, r, p)
	case "sendmessage":
		t.sendMessage(w, p)
	default:
		fail(w, http.StatusNotFound, "Not Found")
	}
}

func (t *Telegram) getUpdates(w http.ResponseWriter, r *http.Request, p map[string]string) {
	offset, _ := strconv.ParseInt(p["offset"], 10, 64)
	limit := 100
	if raw, ok := p["limit"]; ok {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 100 {
			limit = n
		}
	}
	timeout, _ := strconv.Atoi(p["timeout"])
	t.mu.Lock()
	if t.webhook != "" {
		t.mu.Unlock()
		fail(w, http.StatusConflict, "Conflict: can't use getUpdates method while webhook is active; use deleteWebhook to delete the webhook first")
		return
	}
	// Un getUpdates nuevo corta al que estaba esperando (una sola instancia por bot).
	t.pollGen++
	gen := t.pollGen
	t.notify()
	// El offset confirma: lo anterior se descarta para siempre.
	switch {
	case offset > 0:
		kept := t.updates[:0]
		for _, update := range t.updates {
			if update.UpdateID >= offset {
				kept = append(kept, update)
			}
		}
		t.updates = kept
	case offset < 0 && int(-offset) < len(t.updates):
		t.updates = t.updates[len(t.updates)+int(offset):]
	}
	t.mu.Unlock()
	deadline := time.After(time.Duration(timeout) * time.Second)
	for {
		t.mu.Lock()
		if t.pollGen != gen {
			t.mu.Unlock()
			fail(w, http.StatusConflict, "Conflict: terminated by other getUpdates request; make sure that only one bot instance is running")
			return
		}
		pending := append([]notify.TelegramUpdate{}, t.updates[:min(limit, len(t.updates))]...)
		wake := t.wake
		t.mu.Unlock()
		if len(pending) > 0 || timeout <= 0 {
			reply(w, pending)
			return
		}
		select {
		case <-wake:
		case <-deadline:
			reply(w, pending)
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (t *Telegram) sendMessage(w http.ResponseWriter, p map[string]string) {
	rawChat := p["chat_id"]
	if rawChat == "" {
		fail(w, http.StatusBadRequest, "Bad Request: chat_id is empty")
		return
	}
	chatID, err := strconv.ParseInt(rawChat, 10, 64)
	text := p["text"]
	if strings.TrimSpace(text) == "" {
		fail(w, http.StatusBadRequest, "Bad Request: message text is empty")
		return
	}
	plain := text
	switch mode := p["parse_mode"]; mode {
	case "":
	case "HTML":
		parsed, problem := ParseTelegramHTML(text)
		if problem != "" {
			fail(w, http.StatusBadRequest, "Bad Request: can't parse entities: "+problem)
			return
		}
		plain = parsed
	default:
		// MarkdownV2 y Markdown existen, pero Hadouken no los usa.
		fail(w, http.StatusBadRequest, "Bad Request: unsupported parse_mode in simulator: "+mode)
		return
	}
	if strings.TrimSpace(plain) == "" {
		fail(w, http.StatusBadRequest, "Bad Request: message text is empty")
		return
	}
	if len(utf16.Encode([]rune(plain))) > notify.MaxTelegramText {
		fail(w, http.StatusBadRequest, "Bad Request: message is too long")
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil || !t.known[chatID] {
		// Un bot no puede escribirle primero a nadie.
		fail(w, http.StatusBadRequest, "Bad Request: chat not found")
		return
	}
	if t.blocked[chatID] {
		fail(w, http.StatusForbidden, "Forbidden: bot was blocked by the user")
		return
	}
	t.sent = append(t.sent, SentMessage{ChatID: chatID, Text: text, ParseMode: p["parse_mode"], Plain: plain})
	reply(w, map[string]any{"message_id": len(t.sent), "date": time.Now().Unix(),
		"chat": map[string]any{"id": chatID, "type": "private"}, "text": plain})
}

// telegramTags son las etiquetas que admite parse_mode HTML
// (https://core.telegram.org/bots/api#html-style).
var telegramTags = map[string]bool{
	"b": true, "strong": true, "i": true, "em": true, "u": true, "ins": true,
	"s": true, "strike": true, "del": true, "span": true, "tg-spoiler": true,
	"a": true, "tg-emoji": true, "code": true, "pre": true, "blockquote": true,
}

var (
	tagRe    = regexp.MustCompile(`^<(/?)([a-z-]+)((?:\s+[a-z-]+="[^"<>]*")*)\s*>`)
	entityRe = regexp.MustCompile(`^&(lt|gt|amp|quot|#[0-9]+|#x[0-9a-fA-F]+);`)
)

// ParseTelegramHTML valida un texto con parse_mode HTML como Telegram y
// devuelve el texto que ve la persona. problem no vacío explica el rechazo.
func ParseTelegramHTML(text string) (plain, problem string) {
	var out strings.Builder
	var stack []string
	for i := 0; i < len(text); {
		switch text[i] {
		case '<':
			m := tagRe.FindStringSubmatch(text[i:])
			if m == nil {
				return "", "unsupported start tag or unescaped \"<\" at byte offset " + strconv.Itoa(i)
			}
			closing, name, attrs := m[1] == "/", m[2], m[3]
			if !telegramTags[name] {
				return "", "unsupported start tag \"" + name + "\" at byte offset " + strconv.Itoa(i)
			}
			if closing {
				if len(stack) == 0 || stack[len(stack)-1] != name {
					return "", "unmatched end tag \"" + name + "\" at byte offset " + strconv.Itoa(i)
				}
				stack = stack[:len(stack)-1]
			} else {
				if name == "a" && !strings.Contains(attrs, `href="`) {
					return "", "tag \"a\" must have attribute \"href\""
				}
				stack = append(stack, name)
			}
			i += len(m[0])
		case '>':
			return "", "unescaped \">\" at byte offset " + strconv.Itoa(i)
		case '&':
			m := entityRe.FindString(text[i:])
			if m == "" {
				return "", "unsupported entity or unescaped \"&\" at byte offset " + strconv.Itoa(i)
			}
			out.WriteString(html.UnescapeString(m))
			i += len(m)
		default:
			out.WriteByte(text[i])
			i++
		}
	}
	if len(stack) > 0 {
		return "", "can't find end tag corresponding to start tag \"" + stack[len(stack)-1] + "\""
	}
	return out.String(), ""
}
