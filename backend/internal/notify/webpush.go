// Package notify envía los avisos de las alertas por Web Push y por Telegram.
// Los dos canales son gratis: Web Push usa el servicio de push de cada
// navegador con claves VAPID propias y Telegram, un bot de la Bot API.
package notify

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrSubscriptionGone indica que el servicio de push dio la suscripción por
// vencida (HTTP 404 o 410): hay que borrarla.
var ErrSubscriptionGone = errors.New("la suscripción de push ya no existe")

// pushHosts son los servicios de push de los navegadores. Solo se envía a
// ellos: así nadie puede registrar un «endpoint» que haga que el servidor
// llame a otra dirección (SSRF).
var pushHosts = []string{
	"fcm.googleapis.com",                // Chrome, Edge, Opera, Brave, Android
	"updates.push.services.mozilla.com", // Firefox
	"push.services.mozilla.com",
	".notify.windows.com", // Edge heredado (WNS)
	"web.push.apple.com",  // Safari (macOS 13+ e iOS 16.4+)
	".push.apple.com",
}

// VAPID son las claves del servidor para Web Push (RFC 8292).
type VAPID struct {
	private   *ecdsa.PrivateKey
	publicRaw []byte // punto sin comprimir, 65 bytes
	subject   string
}

// GenerateVAPID crea un par de claves nuevo y lo devuelve en base64url, como
// van en VAPID_PUBLIC_KEY y VAPID_PRIVATE_KEY.
func GenerateVAPID() (publicKey, privateKey string, err error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return b64(key.PublicKey().Bytes()), b64(key.Bytes()), nil
}

// ParseVAPID lee las claves del entorno. subject es un mailto: o una URL https
// que el servicio de push usa para contactar al dueño si hay problemas.
func ParseVAPID(publicKey, privateKey, subject string) (*VAPID, error) {
	pub, err := unb64(publicKey)
	if err != nil || len(pub) != 65 || pub[0] != 4 {
		return nil, errors.New("VAPID_PUBLIC_KEY no es una clave P-256 en base64url")
	}
	priv, err := unb64(privateKey)
	if err != nil || len(priv) != 32 {
		return nil, errors.New("VAPID_PRIVATE_KEY no es una clave P-256 en base64url")
	}
	ecdhKey, err := ecdh.P256().NewPrivateKey(priv)
	if err != nil {
		return nil, errors.New("VAPID_PRIVATE_KEY no es válida")
	}
	if !bytes.Equal(ecdhKey.PublicKey().Bytes(), pub) {
		return nil, errors.New("VAPID_PUBLIC_KEY no corresponde a VAPID_PRIVATE_KEY")
	}
	if !strings.HasPrefix(subject, "mailto:") && !strings.HasPrefix(subject, "https://") {
		return nil, errors.New("VAPID_SUBJECT debe empezar con mailto: o https://")
	}
	key := &ecdsa.PrivateKey{D: new(big.Int).SetBytes(priv)}
	key.Curve = elliptic.P256()
	key.X = new(big.Int).SetBytes(pub[1:33])
	key.Y = new(big.Int).SetBytes(pub[33:])
	return &VAPID{private: key, publicRaw: pub, subject: subject}, nil
}

// PublicKey es la clave pública en base64url, la que el navegador necesita
// para suscribirse (applicationServerKey).
func (v *VAPID) PublicKey() string {
	return b64(v.publicRaw)
}

// token firma el JWT de VAPID (ES256) para el origen del servicio de push.
func (v *VAPID) token(audience string, now time.Time) (string, error) {
	header := b64([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": now.Add(12 * time.Hour).Unix(), "sub": v.subject})
	if err != nil {
		return "", err
	}
	signing := header + "." + b64(claims)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, v.private, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return signing + "." + b64(signature), nil
}

// Subscription es lo que el navegador entrega al suscribirse.
type Subscription struct {
	Endpoint string
	P256dh   string // clave pública del navegador, base64url
	Auth     string // secreto de autenticación, base64url
}

// Message es el contenido de un aviso. El service worker (frontend/public/sw.js)
// lo muestra como notificación del sistema.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url,omitempty"`
	Tag   string `json:"tag,omitempty"`
}

// WebPush envía avisos cifrados (RFC 8291, aes128gcm) con VAPID.
type WebPush struct {
	vapid  *VAPID
	client *http.Client
	// extraHosts suma servicios de push permitidos (solo pruebas con un servidor simulado).
	extraHosts []string
}

func NewWebPush(vapid *VAPID, extraHosts []string) *WebPush {
	return &WebPush{vapid: vapid, client: &http.Client{Timeout: 15 * time.Second}, extraHosts: extraHosts}
}

// PublicKey es la clave pública VAPID para el navegador.
func (w *WebPush) PublicKey() string {
	return w.vapid.PublicKey()
}

// ValidEndpoint dice si una URL de suscripción apunta a un servicio de push conocido.
func (w *WebPush) ValidEndpoint(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.User != nil || parsed.Host == "" || len(endpoint) > 1024 {
		return false
	}
	for _, extra := range w.extraHosts {
		if extra != "" && parsed.Host == extra && (parsed.Scheme == "https" || parsed.Scheme == "http") {
			return true
		}
	}
	if parsed.Scheme != "https" || parsed.Port() != "" || net.ParseIP(parsed.Hostname()) != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	for _, allowed := range pushHosts {
		if strings.HasPrefix(allowed, ".") {
			if strings.HasSuffix(host, allowed) {
				return true
			}
		} else if host == allowed {
			return true
		}
	}
	return false
}

// Opciones de envío de RFC 8030 que usa Hadouken.
const (
	// PushTTL es cuánto guarda el servicio de push un aviso si el navegador
	// está apagado (§ 5.2). Una alerta de precio de hace más de una hora ya no sirve.
	PushTTL = 3600
	// PushUrgency (§ 5.3): «high» despierta al teléfono aunque ahorre batería.
	PushUrgency = "high"
)

// Send cifra el mensaje para la suscripción y lo entrega al servicio de push
// (RFC 8030 § 5). Si el servicio pide esperar devuelve *RetryAfterError.
func (w *WebPush) Send(ctx context.Context, sub Subscription, message Message) error {
	if !w.ValidEndpoint(sub.Endpoint) {
		return errors.New("servicio de push no permitido")
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if len(payload) > MaxPushPayload {
		return errors.New("el aviso es demasiado largo para Web Push")
	}
	body, err := Encrypt(sub, payload)
	if err != nil {
		return err
	}
	endpoint, _ := url.Parse(sub.Endpoint)
	token, err := w.vapid.token(endpoint.Scheme+"://"+endpoint.Host, time.Now())
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("Content-Encoding", "aes128gcm")
	request.Header.Set("TTL", strconv.Itoa(PushTTL))
	request.Header.Set("Urgency", PushUrgency)
	if topic := PushTopic(message.Tag); topic != "" {
		// Con Topic el servicio reemplaza un aviso pendiente de la misma alerta (§ 5.4).
		request.Header.Set("Topic", topic)
	}
	request.Header.Set("Authorization", "vapid t="+token+", k="+w.vapid.PublicKey())
	response, err := w.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// El error de net/http trae la URL completa del endpoint: no se repite.
		return errors.New("el servicio de push no respondió")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	switch code := response.StatusCode; {
	case code >= 200 && code < 300:
		return nil
	case code == http.StatusNotFound || code == http.StatusGone:
		return ErrSubscriptionGone
	case code == http.StatusTooManyRequests:
		return &RetryAfterError{Service: "El servicio de push", After: retryAfterHeader(response.Header)}
	case code == http.StatusRequestEntityTooLarge:
		return errors.New("el servicio de push rechazó el aviso por largo (HTTP 413)")
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		// RFC 8292 § 4.2: firma VAPID inválida o clave distinta de la de la suscripción.
		return fmt.Errorf("el servicio de push rechazó la firma VAPID (HTTP %d)", code)
	default:
		return fmt.Errorf("el servicio de push respondió HTTP %d", code)
	}
}

// PushTopic adapta la etiqueta del aviso a la cabecera Topic: hasta 32
// caracteres del alfabeto base64url (RFC 8030 § 5.4). Vacío si no hay etiqueta.
func PushTopic(tag string) string {
	var topic strings.Builder
	for _, r := range tag {
		if topic.Len() == 32 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			topic.WriteRune(r)
		}
	}
	return topic.String()
}

// recordSize es el tamaño de registro declarado (uno solo alcanza: los avisos son cortos).
const recordSize = 4096

// Encrypt arma el cuerpo aes128gcm de RFC 8291 para una suscripción.
func Encrypt(sub Subscription, plaintext []byte) ([]byte, error) {
	uaPublicRaw, err := unb64(sub.P256dh)
	if err != nil {
		return nil, errors.New("clave p256dh inválida")
	}
	authSecret, err := unb64(sub.Auth)
	if err != nil || len(authSecret) < 16 {
		return nil, errors.New("secreto auth inválido")
	}
	if len(plaintext) > recordSize-17-1 {
		return nil, errors.New("el aviso es demasiado largo")
	}
	uaPublic, err := ecdh.P256().NewPublicKey(uaPublicRaw)
	if err != nil {
		return nil, errors.New("clave p256dh inválida")
	}
	local, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	cek, nonce, err := deriveKeys(local, uaPublic, authSecret, salt, local.PublicKey().Bytes(), uaPublicRaw)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	record := append(append([]byte{}, plaintext...), 0x02) // delimitador del último registro
	ciphertext := gcm.Seal(nil, nonce, record, nil)

	asPublic := local.PublicKey().Bytes()
	header := make([]byte, 0, 16+4+1+len(asPublic))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, recordSize)
	header = append(header, byte(len(asPublic)))
	header = append(header, asPublic...)
	return append(header, ciphertext...), nil
}

// deriveKeys calcula la clave de contenido y el nonce (RFC 8291 § 3.3–3.4).
// private y peer son las claves ECDH de un lado y del otro; asPublic y
// uaPublic, las públicas del servidor y del navegador en ese orden fijo.
func deriveKeys(private *ecdh.PrivateKey, peer *ecdh.PublicKey, authSecret, salt, asPublic, uaPublic []byte) ([]byte, []byte, error) {
	shared, err := private.ECDH(peer)
	if err != nil {
		return nil, nil, err
	}
	prkKey, err := hkdf.Extract(sha256.New, shared, authSecret)
	if err != nil {
		return nil, nil, err
	}
	keyInfo := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Expand(sha256.New, prkKey, keyInfo, 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, nil, err
	}
	return cek, nonce, nil
}

// Decrypt descifra un cuerpo aes128gcm del lado del navegador. Lo usan las
// pruebas y el servidor de push simulado para comprobar lo que se envía.
func Decrypt(body []byte, uaPrivate *ecdh.PrivateKey, authSecret []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("cuerpo demasiado corto")
	}
	salt := body[:16]
	idLen := int(body[20])
	if len(body) < 21+idLen {
		return nil, errors.New("cabecera incompleta")
	}
	asPublicRaw := body[21 : 21+idLen]
	asPublic, err := ecdh.P256().NewPublicKey(asPublicRaw)
	if err != nil {
		return nil, err
	}
	cek, nonce, err := deriveKeys(uaPrivate, asPublic, authSecret, salt, asPublicRaw, uaPrivate.PublicKey().Bytes())
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	if err != nil {
		return nil, err
	}
	end := bytes.LastIndexByte(plain, 0x02)
	if end < 0 {
		return nil, errors.New("falta el delimitador")
	}
	return plain[:end], nil
}

// VerifyVAPID comprueba la cabecera Authorization de un envío (para pruebas y
// el servidor simulado): firma ES256 válida con la clave k y audiencia correcta.
func VerifyVAPID(header, audience string) (subject string, err error) {
	if !strings.HasPrefix(header, "vapid ") {
		return "", errors.New("falta el esquema vapid")
	}
	var token, key string
	for _, part := range strings.Split(strings.TrimPrefix(header, "vapid "), ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "t="); ok {
			token = v
		}
		if v, ok := strings.CutPrefix(part, "k="); ok {
			key = v
		}
	}
	pub, err := unb64(key)
	if err != nil || len(pub) != 65 {
		return "", errors.New("clave k inválida")
	}
	pieces := strings.Split(token, ".")
	if len(pieces) != 3 {
		return "", errors.New("JWT inválido")
	}
	signature, err := unb64(pieces[2])
	if err != nil || len(signature) != 64 {
		return "", errors.New("firma inválida")
	}
	publicKey := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(pub[1:33]), Y: new(big.Int).SetBytes(pub[33:])}
	digest := sha256.Sum256([]byte(pieces[0] + "." + pieces[1]))
	if !ecdsa.Verify(publicKey, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		return "", errors.New("la firma no corresponde")
	}
	rawClaims, err := unb64(pieces[1])
	if err != nil {
		return "", err
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		return "", err
	}
	if claims.Aud != audience {
		return "", fmt.Errorf("audiencia %q, se esperaba %q", claims.Aud, audience)
	}
	if time.Unix(claims.Exp, 0).Before(time.Now()) || time.Unix(claims.Exp, 0).After(time.Now().Add(24*time.Hour)) {
		return "", errors.New("vencimiento fuera de rango")
	}
	return claims.Sub, nil
}

func b64(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

// unb64 acepta base64url con o sin relleno (los navegadores mandan sin).
func unb64(value string) ([]byte, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "=")
	value = strings.NewReplacer("+", "-", "/", "_").Replace(value)
	return base64.RawURLEncoding.DecodeString(value)
}
