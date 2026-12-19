package security

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"agente-hadoken/backend/internal/storage"
)

func newTestAuth(t *testing.T) *Auth {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	auth, err := New("JOS", "clave-local-de-prueba", false, store)
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

func TestRegisterThenLoginWithEmail(t *testing.T) {
	auth := newTestAuth(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/register", nil)
	if err := auth.Register(rec, req, " Ana@Correo.com.py ", "una-clave-larga"); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Fatal("Register() should start a session")
	}
	if err := auth.Register(httptest.NewRecorder(), req, "ana@correo.com.py", "otra-clave-larga"); !errors.Is(err, storage.ErrEmailTaken) {
		t.Fatalf("duplicate Register() error = %v", err)
	}
	user, err := auth.checkCredentials(context.Background(), "ANA@correo.com.py", "una-clave-larga")
	if err != nil || user != "ana@correo.com.py" {
		t.Fatalf("checkCredentials() = %q, %v", user, err)
	}
	if _, err := auth.checkCredentials(context.Background(), "ana@correo.com.py", "mala"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password error = %v", err)
	}
	if auth.IsAdmin(user) || !auth.IsAdmin("JOS") {
		t.Fatal("only the .env user is admin")
	}
}

func TestRegisterValidation(t *testing.T) {
	auth := newTestAuth(t)
	req := httptest.NewRequest("POST", "/api/v1/register", nil)
	if err := auth.Register(httptest.NewRecorder(), req, "no-es-correo", "una-clave-larga"); !errors.Is(err, ErrInvalidEmail) {
		t.Fatalf("invalid email error = %v", err)
	}
	if err := auth.Register(httptest.NewRecorder(), req, "ana@correo.com.py", "corta"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("short password error = %v", err)
	}
}

func TestSesionSobreviveAlReinicio(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	first, err := New("JOS", "clave-local-de-prueba", false, store)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/login", nil)
	if err := first.Login(rec, req, "JOS", "clave-local-de-prueba"); err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d", len(cookies))
	}

	// Un Auth nuevo sobre la misma base simula un reinicio o una segunda instancia.
	second, err := New("JOS", "clave-local-de-prueba", false, store)
	if err != nil {
		t.Fatal(err)
	}
	withCookie := httptest.NewRequest("GET", "/api/v1/session", nil)
	withCookie.AddCookie(cookies[0])
	if user, ok := second.User(withCookie); !ok || user != "JOS" {
		t.Fatalf("User() tras reinicio = %q, %v", user, ok)
	}
	second.Logout(httptest.NewRecorder(), withCookie)
	if _, ok := first.User(withCookie); ok {
		t.Fatal("la sesión cerrada en una instancia sigue abierta en la otra")
	}
}
