package notifytest

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"agente-hadoken/backend/internal/notify"
)

// PushMessage es un aviso que llegó al servicio de push simulado, ya descifrado.
type PushMessage struct {
	Message notify.Message `json:"message"`
	Subject string         `json:"subject"`
	TTL     string         `json:"ttl"`
	Urgency string         `json:"urgency"`
	Topic   string         `json:"topic,omitempty"`
}

// Push imita un servicio de Web Push con un «navegador» propio: genera las
// claves de la suscripción, comprueba lo que exigen RFC 8030 (TTL, Urgency,
// Topic, tamaño), RFC 8291 (cifrado aes128gcm) y RFC 8292 (firma VAPID con
// la clave de la suscripción) y descifra cada aviso, como haría un navegador.
// Las respuestas siguen esas RFC: 201 con Location, 400, 403, 410, 413 y 429.
type Push struct {
	private *ecdh.PrivateKey
	auth    []byte

	mu       sync.Mutex
	received []PushMessage
	errors   []string
	gone     bool
	throttle int
	// serverKey es la applicationServerKey con la que se suscribió el
	// navegador (base64url). Con valor, un envío firmado con otra clave da 403.
	serverKey string
	nextID    int
}

// MaxBody es el cuerpo cifrado más grande que acepta (RFC 8030 § 7.2: al
// menos 4096 bytes; los servicios reales aceptan justo eso).
const MaxBody = 4096

// NewPush crea el servicio con un par de claves de navegador nuevo.
func NewPush() *Push {
	private, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return &Push{private: private, auth: auth}
}

// Subscription devuelve la suscripción que «el navegador» entregaría, con el
// endpoint en baseURL (por ejemplo, la URL de un httptest.Server).
func (p *Push) Subscription(baseURL string) notify.Subscription {
	return notify.Subscription{
		Endpoint: strings.TrimRight(baseURL, "/") + "/push/simulado",
		P256dh:   base64.RawURLEncoding.EncodeToString(p.private.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(p.auth),
	}
}

// BindServerKey ata la suscripción a una clave VAPID pública, como
// pushManager.subscribe({applicationServerKey}). Envíos con otra clave: 403.
func (p *Push) BindServerKey(publicKey string) {
	p.mu.Lock()
	p.serverKey = publicKey
	p.mu.Unlock()
}

// Gone hace que el servicio responda 410: la suscripción venció.
func (p *Push) Gone() {
	p.mu.Lock()
	p.gone = true
	p.mu.Unlock()
}

// Throttle hace que los próximos n envíos respondan 429 con Retry-After: 1.
func (p *Push) Throttle(n int) {
	p.mu.Lock()
	p.throttle = n
	p.mu.Unlock()
}

// Received devuelve los avisos descifrados.
func (p *Push) Received() []PushMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]PushMessage(nil), p.received...)
}

// Errors devuelve los envíos rechazados, con el motivo.
func (p *Push) Errors() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.errors...)
}

func (p *Push) reject(w http.ResponseWriter, code int, reason string) {
	p.mu.Lock()
	p.errors = append(p.errors, reason)
	p.mu.Unlock()
	http.Error(w, reason, code)
}

var (
	urgencies = map[string]bool{"very-low": true, "low": true, "normal": true, "high": true}
	topicRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
)

func (p *Push) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/_sim/subscription":
		// Para pruebas manuales: la suscripción en el formato de PushSubscription.toJSON().
		sub := p.Subscription("http://" + r.Host)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(map[string]any{"endpoint": sub.Endpoint, "expirationTime": nil, "keys": map[string]string{"p256dh": sub.P256dh, "auth": sub.Auth}})
		return
	case "/_sim/messages":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.Received())
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/push/") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		p.reject(w, http.StatusMethodNotAllowed, "solo POST")
		return
	}
	p.mu.Lock()
	gone, throttled, serverKey := p.gone, p.throttle > 0, p.serverKey
	if throttled {
		p.throttle--
	}
	p.mu.Unlock()
	if gone {
		http.Error(w, "push subscription has unsubscribed or expired", http.StatusGone)
		return
	}
	if throttled {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	// RFC 8030 § 5.2: sin TTL, 400.
	ttl := r.Header.Get("TTL")
	if n, err := strconv.Atoi(ttl); err != nil || n < 0 {
		p.reject(w, http.StatusBadRequest, "RFC 8030: falta TTL o no es un entero")
		return
	}
	// § 5.3: Urgency es opcional, pero con uno de los cuatro valores.
	urgency := r.Header.Get("Urgency")
	if urgency != "" && !urgencies[urgency] {
		p.reject(w, http.StatusBadRequest, "RFC 8030: Urgency inválido "+urgency)
		return
	}
	// § 5.4: Topic de hasta 32 caracteres base64url.
	topic := r.Header.Get("Topic")
	if topic != "" && !topicRe.MatchString(topic) {
		p.reject(w, http.StatusBadRequest, "RFC 8030: Topic inválido")
		return
	}
	// RFC 8291 § 4: solo aes128gcm.
	if r.Header.Get("Content-Encoding") != "aes128gcm" {
		p.reject(w, http.StatusBadRequest, "RFC 8291: Content-Encoding distinto de aes128gcm")
		return
	}
	// RFC 8292 § 4.2: sin firma, 401; firma inválida o de otra clave, 403.
	authorization := r.Header.Get("Authorization")
	if authorization == "" {
		p.reject(w, http.StatusUnauthorized, "RFC 8292: falta Authorization vapid")
		return
	}
	subject, err := notify.VerifyVAPID(authorization, "http://"+r.Host)
	if err != nil {
		p.reject(w, http.StatusForbidden, "RFC 8292: "+err.Error())
		return
	}
	if serverKey != "" && !strings.Contains(authorization, "k="+serverKey) {
		p.reject(w, http.StatusForbidden, "RFC 8292: la clave k no es la de la suscripción")
		return
	}
	if !strings.HasPrefix(subject, "mailto:") && !strings.HasPrefix(subject, "https://") {
		p.reject(w, http.StatusForbidden, "RFC 8292: sub debe ser mailto: o https:")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
	if len(body) > MaxBody {
		p.reject(w, http.StatusRequestEntityTooLarge, "RFC 8030: cuerpo de más de 4096 bytes")
		return
	}
	plain, err := notify.Decrypt(body, p.private, p.auth)
	if err != nil {
		p.reject(w, http.StatusBadRequest, "RFC 8291: "+err.Error())
		return
	}
	var message notify.Message
	if err := json.Unmarshal(plain, &message); err != nil {
		p.reject(w, http.StatusBadRequest, "JSON: "+err.Error())
		return
	}
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	p.received = append(p.received, PushMessage{Message: message, Subject: subject, TTL: ttl, Urgency: urgency, Topic: topic})
	p.mu.Unlock()
	// § 5: 201 Created y Location con el recurso del mensaje.
	w.Header().Set("Location", fmt.Sprintf("http://%s/message/%d", r.Host, id))
	w.WriteHeader(http.StatusCreated)
}
