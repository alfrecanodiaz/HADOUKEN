package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	BindAddress  string
	User         string
	Password     string
	CookieSecure bool
	DatabasePath string
	// DatabaseURL (postgres://…) activa Postgres; vacía, se usa SQLite en DatabasePath.
	DatabaseURL       string
	LogFormat         string
	LogLevel          string
	CoinGeckoAPIKey   string
	CoinGeckoAPIBase  string
	CoinGeckoMaxPages int
	MarketRefresh     time.Duration
	// HistoryRetention es cuánto se guardan los puntos diarios; 0 es sin límite.
	HistoryRetention time.Duration
	// Carga inicial del historial largo (CoinGecko market_chart, Binance de respaldo).
	HistoryBackfillTop      int
	HistoryBackfillInterval time.Duration
	CoinGeckoDemoAPIKey     string
	BinanceAPIBase          string
	FrankfurterAPIBase      string
	FearGreedAPIBase        string
	AllowSignup             bool
	// Guaraní: BCP (Frankfurter v2) y casas de cambio.
	FrankfurterV2Base string
	DolarPyAPIBase    string
	VolpeAPIBase      string
	CriptoYaAPIBase   string
	ExchangeRefresh   time.Duration
	// Alertas (fase 6). Sin claves VAPID ni token de Telegram, la función queda oculta.
	VAPIDPublicKey   string
	VAPIDPrivateKey  string
	VAPIDSubject     string
	TelegramBotToken string
	TelegramAPIBase  string
	// PublicBaseURL (https://…) arma enlaces absolutos en los mensajes de Telegram.
	PublicBaseURL string
	// WebPushExtraHosts suma servicios de push permitidos: solo para probar con un servidor simulado.
	WebPushExtraHosts []string
}

// PushConfigured dice si están las claves VAPID (Web Push).
func (c Config) PushConfigured() bool {
	return c.VAPIDPublicKey != "" && c.VAPIDPrivateKey != ""
}

func Load() (Config, error) {
	_ = godotenv.Load("../.env", ".env")

	bindAddress := env("APP_BIND_ADDR", "127.0.0.1:8080")
	if port := env("PORT", ""); port != "" {
		if _, _, err := net.SplitHostPort(port); err == nil {
			bindAddress = port
		} else {
			portNumber, err := strconv.Atoi(port)
			if err != nil || portNumber < 1 || portNumber > 65535 {
				return Config{}, fmt.Errorf("PORT debe ser un puerto válido")
			}
			bindAddress = net.JoinHostPort("", strconv.Itoa(portNumber))
		}
	}

	cfg := Config{
		BindAddress:      bindAddress,
		User:             env("APP_USER", "JOS"),
		Password:         env("APP_PASSWORD", ""),
		CookieSecure:     strings.EqualFold(env("COOKIE_SECURE", "false"), "true"),
		DatabasePath:     env("DATABASE_PATH", "../data/market.db"),
		DatabaseURL:      env("DATABASE_URL", ""),
		LogFormat:        strings.ToLower(env("LOG_FORMAT", "text")),
		LogLevel:         strings.ToLower(env("LOG_LEVEL", "info")),
		CoinGeckoAPIKey:  strings.TrimSpace(os.Getenv("COINGECKO_API_KEY")),
		CoinGeckoAPIBase: strings.TrimRight(env("COINGECKO_API_BASE", "https://pro-api.coingecko.com/api/v3"), "/"),
		// Clave gratis del plan Demo: solo para la carga del historial (10 mil llamadas por mes).
		CoinGeckoDemoAPIKey: strings.TrimSpace(os.Getenv("COINGECKO_DEMO_API_KEY")),
		// Dominio de Binance solo para datos públicos de mercado, sin clave.
		BinanceAPIBase:     strings.TrimRight(env("BINANCE_API_BASE", "https://data-api.binance.vision"), "/"),
		FrankfurterAPIBase: strings.TrimRight(env("FRANKFURTER_API_BASE", "https://api.frankfurter.dev/v1"), "/"),
		FearGreedAPIBase:   strings.TrimRight(env("FEAR_GREED_API_BASE", "https://api.alternative.me"), "/"),
		AllowSignup:        strings.EqualFold(env("ALLOW_SIGNUP", "false"), "true"),
		FrankfurterV2Base:  strings.TrimRight(env("FRANKFURTER_V2_API_BASE", "https://api.frankfurter.dev/v2"), "/"),
		DolarPyAPIBase:     strings.TrimRight(env("DOLARPY_API_BASE", "https://dolar.melizeche.com/api/1.0"), "/"),
		VolpeAPIBase:       strings.TrimRight(env("VOLPE_API_BASE", "https://cotizaciones.volpe.com.py/api"), "/"),
		CriptoYaAPIBase:    strings.TrimRight(env("CRIPTOYA_API_BASE", "https://criptoya.com/api"), "/"),
		VAPIDPublicKey:     strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		VAPIDPrivateKey:    strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		VAPIDSubject:       env("VAPID_SUBJECT", ""),
		TelegramBotToken:   strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		TelegramAPIBase:    strings.TrimRight(env("TELEGRAM_API_BASE", "https://api.telegram.org"), "/"),
		PublicBaseURL:      strings.TrimRight(env("PUBLIC_BASE_URL", ""), "/"),
	}
	for _, host := range strings.Split(os.Getenv("WEB_PUSH_EXTRA_HOSTS"), ",") {
		if host = strings.TrimSpace(host); host != "" {
			cfg.WebPushExtraHosts = append(cfg.WebPushExtraHosts, host)
		}
	}
	if (cfg.VAPIDPublicKey == "") != (cfg.VAPIDPrivateKey == "") {
		return Config{}, fmt.Errorf("para Web Push configurá VAPID_PUBLIC_KEY y VAPID_PRIVATE_KEY juntas (go run ./cmd/vapid las genera)")
	}
	if cfg.PushConfigured() && cfg.VAPIDSubject == "" {
		return Config{}, fmt.Errorf("VAPID_SUBJECT es obligatoria con Web Push: un mailto: o una URL https de contacto")
	}
	if cfg.PublicBaseURL != "" && !strings.HasPrefix(cfg.PublicBaseURL, "https://") && !strings.HasPrefix(cfg.PublicBaseURL, "http://127.0.0.1") && !strings.HasPrefix(cfg.PublicBaseURL, "http://localhost") {
		return Config{}, fmt.Errorf("PUBLIC_BASE_URL debe empezar con https://")
	}
	if cfg.Password == "" {
		return Config{}, fmt.Errorf("APP_PASSWORD no está configurada; define el acceso local en el archivo .env")
	}
	if cfg.User == "" {
		return Config{}, fmt.Errorf("APP_USER no puede estar vacío")
	}

	maxPages, err := positiveOrZeroInt("COINGECKO_MAX_PAGES", 0)
	if err != nil {
		return Config{}, err
	}
	cfg.CoinGeckoMaxPages = maxPages

	refreshSeconds, err := positiveInt("MARKET_REFRESH_SECONDS", 60)
	if err != nil {
		return Config{}, err
	}
	if refreshSeconds < 60 {
		return Config{}, fmt.Errorf("MARKET_REFRESH_SECONDS debe ser al menos 60 para respetar la cuota del proveedor")
	}
	cfg.MarketRefresh = time.Duration(refreshSeconds) * time.Second

	exchangeMinutes, err := positiveInt("EXCHANGE_REFRESH_MINUTES", 10)
	if err != nil {
		return Config{}, err
	}
	if exchangeMinutes < 5 {
		return Config{}, fmt.Errorf("EXCHANGE_REFRESH_MINUTES debe ser al menos 5 para no sobrecargar las fuentes comunitarias")
	}
	cfg.ExchangeRefresh = time.Duration(exchangeMinutes) * time.Minute

	retentionDays, err := positiveOrZeroInt("HISTORY_RETENTION_DAYS", 0)
	if err != nil {
		return Config{}, err
	}
	if retentionDays > 0 && retentionDays < 90 {
		return Config{}, fmt.Errorf("HISTORY_RETENTION_DAYS debe ser 0 (sin límite) o al menos 90: el historial guarda horas por 90 días")
	}
	cfg.HistoryRetention = time.Duration(retentionDays) * 24 * time.Hour

	backfillTop, err := positiveOrZeroInt("HISTORY_BACKFILL_TOP", 100)
	if err != nil {
		return Config{}, err
	}
	cfg.HistoryBackfillTop = backfillTop
	backfillSeconds, err := positiveInt("HISTORY_BACKFILL_SECONDS", 40)
	if err != nil {
		return Config{}, err
	}
	if backfillSeconds < 15 {
		return Config{}, fmt.Errorf("HISTORY_BACKFILL_SECONDS debe ser al menos 15 para respetar el límite gratis de CoinGecko")
	}
	cfg.HistoryBackfillInterval = time.Duration(backfillSeconds) * time.Second

	if !isLoopback(cfg.BindAddress) {
		publicAccess := strings.EqualFold(env("PUBLIC_ACCESS", "false"), "true")
		if !publicAccess {
			return Config{}, fmt.Errorf("el bind no local requiere PUBLIC_ACCESS=true")
		}
		if len(cfg.Password) < 16 {
			return Config{}, fmt.Errorf("para acceso público APP_PASSWORD debe tener al menos 16 caracteres")
		}
		if !cfg.CookieSecure {
			return Config{}, fmt.Errorf("para acceso público configura COOKIE_SECURE=true y publica el servicio detrás de HTTPS")
		}
	}

	if cfg.LogFormat != "text" && cfg.LogFormat != "json" {
		return Config{}, fmt.Errorf("LOG_FORMAT debe ser text o json")
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("LOG_LEVEL debe ser debug, info, warn o error")
	}

	if cfg.DatabaseURL != "" {
		if !isPostgresURL(cfg.DatabaseURL) {
			return Config{}, fmt.Errorf("DATABASE_URL debe empezar con postgres:// o postgresql://")
		}
		return cfg, nil
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DatabasePath), 0700); err != nil {
		return Config{}, fmt.Errorf("crear carpeta de base de datos: %w", err)
	}
	return cfg, nil
}

// DatabaseDSN es lo que recibe storage.Open: la URL de Postgres si está
// configurada o, si no, la ruta del archivo SQLite.
func (c Config) DatabaseDSN() string {
	if c.DatabaseURL != "" {
		return c.DatabaseURL
	}
	return c.DatabasePath
}

func isPostgresURL(value string) bool {
	lower := strings.ToLower(value)
	return strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://")
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func positiveInt(key string, fallback int) (int, error) {
	value := env(key, strconv.Itoa(fallback))
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s debe ser un entero positivo", key)
	}
	return parsed, nil
}

func positiveOrZeroInt(key string, fallback int) (int, error) {
	value := env(key, strconv.Itoa(fallback))
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("%s debe ser cero o un entero positivo", key)
	}
	return parsed, nil
}

func isLoopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
}
