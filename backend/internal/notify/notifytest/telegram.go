package notifytest

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"agente-hadoken/backend/internal/notify"
)

// SentMessage es un mensaje que el bot mandó a un chat.
type SentMessage struct {
	ChatID int64  `json:"chat_id"`
	Text   string `json:"text"`
}

// Telegram imita la Bot API: getMe, getUpdates (long polling), sendMessage y
// deleteWebhook. Los mensajes de las personas se simulan con UserSays.
type Telegram struct {
	Token       string
	BotUsername string

	mu      sync.Mutex
	nextID  int64
	updates []notify.TelegramUpdate
	sent    []SentMessage
	blocked map[int64]bool
	wake    chan struct{}
}

// NewTelegram crea un bot simulado que acepta solo el token indicado.
func NewTelegram(token, botUsername string) *Telegram {
	return &Telegram{Token: token, BotUsername: botUsername, nextID: 1, blocked: map[int64]bool{}, wake: make(chan struct{})}
}

// UserSays simula que una persona le escribe al bot por privado.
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
	close(t.wake)
	t.wake = make(chan struct{})
}

// Block simula que la persona bloqueó el bot: sendMessage responde 403.
func (t *Telegram) Block(chatID int64) {
	t.mu.Lock()
	t.blocked[chatID] = true
	t.mu.Unlock()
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
	if !ok || r.Method != http.MethodPost {
		fail(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	var params map[string]any
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&params)
	switch rest {
	case "getMe":
		reply(w, map[string]any{"id": 1, "is_bot": true, "username": t.BotUsername})
	case "deleteWebhook":
		reply(w, true)
	case "getUpdates":
		offset := int64(number(params["offset"]))
		wait := time.Duration(number(params["timeout"])) * time.Second
		deadline := time.After(wait)
		for {
			t.mu.Lock()
			pending := []notify.TelegramUpdate{}
			for _, update := range t.updates {
				if update.UpdateID >= offset {
					pending = append(pending, update)
				}
			}
			wake := t.wake
			t.mu.Unlock()
			if len(pending) > 0 || wait == 0 {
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
	case "sendMessage":
		chatID := int64(number(params["chat_id"]))
		t.mu.Lock()
		blocked := t.blocked[chatID]
		if !blocked {
			t.sent = append(t.sent, SentMessage{ChatID: chatID, Text: params["text"].(string)})
		}
		t.mu.Unlock()
		if blocked {
			fail(w, http.StatusForbidden, "Forbidden: bot was blocked by the user")
			return
		}
		reply(w, map[string]any{"message_id": len(t.Sent())})
	default:
		fail(w, http.StatusNotFound, "Not Found: method not found")
	}
}

func number(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case string:
		n, _ := strconv.ParseFloat(v, 64)
		return n
	}
	return 0
}
