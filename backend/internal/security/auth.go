package security

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"agente-hadoken/backend/internal/storage"
)

const (
	cookieName  = "hadoken_session"
	sessionTTL  = 12 * time.Hour
	loginWindow = time.Minute
	loginLimit  = 5
	// Costo de bcrypt para contraseñas de cuentas guardadas en la base.
	accountCost = 12
	minPassword = 10
	maxPassword = 72 // límite de bcrypt en bytes
)

// UserStore es la parte de storage que usa la autenticación de cuentas propias.
type UserStore interface {
	UserByEmail(ctx context.Context, email string) (storage.User, error)
	CreateUser(ctx context.Context, email, passwordHash string) (storage.User, error)
}

// SessionStore guarda las sesiones fuera del proceso (en la base), así
// sobreviven a reinicios y las comparten varias instancias. Recibe el hash del
// token, nunca el token.
type SessionStore interface {
	CreateSession(ctx context.Context, tokenHash, userKey, userAgent string, expiresAt time.Time) error
	SessionUser(ctx context.Context, tokenHash string, now time.Time) (string, error)
	DeleteSession(ctx context.Context, tokenHash string) error
}

var (
	ErrInvalidCredentials = errors.New("credenciales inválidas")
	ErrInvalidEmail       = errors.New("correo inválido")
	ErrWeakPassword       = errors.New("contraseña inválida")
)

type loginAttempts struct {
	count int
	start time.Time
}

type Auth struct {
	user         string
	passwordHash []byte
	cookieSecure bool
	users        UserStore
	dummyHash    []byte
	sessions     SessionStore
	mu           sync.Mutex
	attempts     map[string]loginAttempts
}

var ErrRateLimited = errors.New("límite de intentos alcanzado")

// New arma la autenticación. Si users también implementa SessionStore (como
// storage.Store), las sesiones se guardan en la base; si no, en memoria.
func New(user, password string, cookieSecure bool, users UserStore) (*Auth, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 4)
	if err != nil {
		return nil, err
	}
	// Hash de relleno: con correos inexistentes se compara igual contra algo,
	// así el tiempo de respuesta no revela qué cuentas existen.
	dummy, err := bcrypt.GenerateFromPassword([]byte("hadouken-sin-cuenta"), accountCost)
	if err != nil {
		return nil, err
	}
	sessions, ok := users.(SessionStore)
	if !ok || users == nil {
		sessions = newMemorySessions()
	}
	return &Auth{
		user:         user,
		passwordHash: hash,
		cookieSecure: cookieSecure,
		users:        users,
		dummyHash:    dummy,
		sessions:     sessions,
		attempts:     make(map[string]loginAttempts),
	}, nil
}

func (a *Auth) Login(w http.ResponseWriter, r *http.Request, user, password string) error {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if !a.allowAttempt(ip, time.Now()) {
		return ErrRateLimited
	}
	sessionUser, err := a.checkCredentials(r.Context(), user, password)
	if err != nil {
		return err
	}
	a.mu.Lock()
	delete(a.attempts, ip)
	a.mu.Unlock()
	return a.startSession(w, r, sessionUser)
}

// Register crea una cuenta propia con correo y contraseña e inicia la sesión.
func (a *Auth) Register(w http.ResponseWriter, r *http.Request, email, password string) error {
	if a.users == nil {
		return errors.New("registro no disponible")
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if !a.allowAttempt(ip, time.Now()) {
		return ErrRateLimited
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if !validEmail(email) {
		return ErrInvalidEmail
	}
	if len(password) < minPassword || len(password) > maxPassword {
		return ErrWeakPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), accountCost)
	if err != nil {
		return err
	}
	created, err := a.users.CreateUser(r.Context(), email, string(hash))
	if err != nil {
		return err
	}
	return a.startSession(w, r, created.Email)
}

// IsAdmin indica si la sesión pertenece a la cuenta de administración del .env.
func (a *Auth) IsAdmin(user string) bool {
	return user == a.user
}

func (a *Auth) checkCredentials(ctx context.Context, user, password string) (string, error) {
	if subtleCompare(user, a.user) {
		if bcrypt.CompareHashAndPassword(a.passwordHash, []byte(password)) != nil {
			return "", ErrInvalidCredentials
		}
		return a.user, nil
	}
	if a.users == nil || !strings.Contains(user, "@") {
		return "", ErrInvalidCredentials
	}
	account, err := a.users.UserByEmail(ctx, strings.ToLower(strings.TrimSpace(user)))
	if err != nil {
		_ = bcrypt.CompareHashAndPassword(a.dummyHash, []byte(password))
		return "", ErrInvalidCredentials
	}
	if bcrypt.CompareHashAndPassword([]byte(account.PasswordHash), []byte(password)) != nil {
		return "", ErrInvalidCredentials
	}
	return account.Email, nil
}

func validEmail(email string) bool {
	if len(email) < 6 || len(email) > 254 || strings.ContainsAny(email, " <>") {
		return false
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		return false
	}
	at := strings.LastIndex(email, "@")
	return at > 0 && strings.Contains(email[at+1:], ".")
}

// hashToken es lo que se guarda en la base en lugar del token de la cookie.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (a *Auth) startSession(w http.ResponseWriter, r *http.Request, user string) error {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	expires := time.Now().Add(sessionTTL)
	if err := a.sessions.CreateSession(r.Context(), hashToken(token), user, r.UserAgent(), expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	return nil
}

func (a *Auth) User(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return "", false
	}
	if cookie.Value == "" || len(cookie.Value) > 128 {
		return "", false
	}
	user, err := a.sessions.SessionUser(r.Context(), hashToken(cookie.Value), time.Now())
	if err != nil {
		if !errors.Is(err, storage.ErrNotFound) {
			slog.Error("no se pudo leer la sesión", "error", err)
		}
		return "", false
	}
	return user, true
}

func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(cookieName); err == nil && cookie.Value != "" {
		if err := a.sessions.DeleteSession(r.Context(), hashToken(cookie.Value)); err != nil {
			slog.Error("no se pudo cerrar la sesión", "error", err)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
	})
}

func (a *Auth) allowAttempt(ip string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	attempt := a.attempts[ip]
	if now.Sub(attempt.start) >= loginWindow {
		attempt = loginAttempts{start: now}
	}
	if attempt.count >= loginLimit {
		a.attempts[ip] = attempt
		return false
	}
	attempt.count++
	a.attempts[ip] = attempt
	return true
}

func subtleCompare(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	var mismatch byte
	for i := range left {
		mismatch |= left[i] ^ right[i]
	}
	return mismatch == 0 && strings.TrimSpace(left) == left
}

// memorySessions guarda las sesiones en el proceso. Se usa solo si no hay base
// (pruebas); se pierden al reiniciar.
type memorySessions struct {
	mu       sync.Mutex
	sessions map[string]memorySession
}

type memorySession struct {
	user    string
	expires time.Time
}

func newMemorySessions() *memorySessions {
	return &memorySessions{sessions: make(map[string]memorySession)}
}

func (m *memorySessions) CreateSession(_ context.Context, tokenHash, userKey, _ string, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[tokenHash] = memorySession{user: userKey, expires: expiresAt}
	return nil
}

func (m *memorySessions) SessionUser(_ context.Context, tokenHash string, now time.Time) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.sessions[tokenHash]
	if !ok {
		return "", storage.ErrNotFound
	}
	if !now.Before(current.expires) {
		delete(m.sessions, tokenHash)
		return "", storage.ErrNotFound
	}
	return current.user, nil
}

func (m *memorySessions) DeleteSession(_ context.Context, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tokenHash)
	return nil
}
