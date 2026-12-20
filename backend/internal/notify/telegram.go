package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrChatBlocked indica que la persona bloqueó el bot o borró el chat (HTTP 403):
// hay que desvincularlo.
var ErrChatBlocked = errors.New("el chat de Telegram ya no acepta mensajes")

// Telegram habla con la Bot API (https://core.telegram.org/bots/api). El token
// va en la URL de cada llamada, así que los errores nunca la repiten.
type Telegram struct {
	base   string
	token  string
	client *http.Client
}

// NewTelegram crea el cliente. base es https://api.telegram.org o, en pruebas,
// la URL de un servidor simulado.
func NewTelegram(base, token string) *Telegram {
	return &Telegram{base: base, token: token, client: &http.Client{Timeout: 40 * time.Second}}
}

// TelegramChat es el chat de un mensaje recibido.
type TelegramChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
}

// TelegramUpdate es un mensaje que le llegó al bot.
type TelegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string       `json:"text"`
		Chat TelegramChat `json:"chat"`
	} `json:"message"`
}

// telegramResponse es la respuesta de cualquier método de la Bot API
// (https://core.telegram.org/bots/api#making-requests).
type telegramResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

func (t *Telegram) call(ctx context.Context, method string, params any, result any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/bot"+t.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New("Telegram: no se pudo armar el pedido")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := t.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Telegram no respondió")
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return errors.New("Telegram: respuesta incompleta")
	}
	var decoded telegramResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return fmt.Errorf("Telegram respondió HTTP %d sin JSON", response.StatusCode)
	}
	if !decoded.OK {
		switch {
		case decoded.ErrorCode == http.StatusForbidden,
			decoded.ErrorCode == http.StatusBadRequest && strings.Contains(decoded.Description, "chat not found"):
			// Bloqueó el bot, borró el chat o la cuenta: no hay a quién mandarle.
			return ErrChatBlocked
		case decoded.ErrorCode == http.StatusTooManyRequests:
			after := time.Duration(decoded.Parameters.RetryAfter) * time.Second
			if after <= 0 {
				after = time.Minute
			}
			return &RetryAfterError{Service: "Telegram", After: after}
		case decoded.ErrorCode == http.StatusUnauthorized:
			return errors.New("Telegram rechazó el token del bot (revisá TELEGRAM_BOT_TOKEN)")
		case decoded.ErrorCode == http.StatusConflict:
			return errors.New("Telegram: hay otra instancia leyendo el bot o un webhook activo (HTTP 409)")
		}
		return fmt.Errorf("Telegram respondió %d: %s", decoded.ErrorCode, decoded.Description)
	}
	if result != nil {
		return json.Unmarshal(decoded.Result, result)
	}
	return nil
}

// BotUsername pregunta el usuario del bot (getMe), para armar el enlace t.me/<bot>.
func (t *Telegram) BotUsername(ctx context.Context) (string, error) {
	var me struct {
		Username string `json:"username"`
	}
	if err := t.call(ctx, "getMe", map[string]any{}, &me); err != nil {
		return "", err
	}
	if me.Username == "" {
		return "", errors.New("Telegram no devolvió el usuario del bot")
	}
	return me.Username, nil
}

// Updates trae los mensajes nuevos (long polling: espera hasta wait).
func (t *Telegram) Updates(ctx context.Context, offset int64, wait time.Duration) ([]TelegramUpdate, error) {
	var updates []TelegramUpdate
	err := t.call(ctx, "getUpdates", map[string]any{
		"offset": offset, "timeout": int(wait.Seconds()), "allowed_updates": []string{"message"},
	}, &updates)
	return updates, err
}

// ParseModeHTML es el formato de los avisos (https://core.telegram.org/bots/api#html-style).
const ParseModeHTML = "HTML"

// SendMessage manda un texto a un chat. parseMode vacío manda texto plano
// (las respuestas del bot); ParseModeHTML, un aviso armado con TelegramHTML.
func (t *Telegram) SendMessage(ctx context.Context, chatID int64, text, parseMode string) error {
	params := map[string]any{
		"chat_id": chatID, "text": text,
		// link_preview_options reemplaza a disable_web_page_preview (Bot API 7.0).
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if parseMode != "" {
		params["parse_mode"] = parseMode
	}
	return t.call(ctx, "sendMessage", params, nil)
}

// DeleteWebhook apaga un webhook previo: con webhook activo getUpdates no funciona.
func (t *Telegram) DeleteWebhook(ctx context.Context) error {
	return t.call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil)
}

// StartLink arma el enlace que abre el bot con un código de vinculación.
func StartLink(botUsername, code string) string {
	return "https://t.me/" + url.PathEscape(botUsername) + "?start=" + url.QueryEscape(code)
}

// ChatName es un nombre corto para mostrar el chat vinculado.
func ChatName(chat TelegramChat) string {
	if chat.Username != "" {
		return "@" + chat.Username
	}
	if chat.FirstName != "" {
		return chat.FirstName
	}
	return "chat " + strconv.FormatInt(chat.ID, 10)
}
