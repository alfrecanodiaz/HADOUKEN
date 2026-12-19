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
	BindAddress        string
	User               string
	Password           string
	CookieSecure       bool
	DatabasePath       string
	CoinGeckoAPIKey    string
	CoinGeckoAPIBase   string
	CoinGeckoMaxPages  int
	MarketRefresh      time.Duration
	HistoryRetention   time.Duration
	FrankfurterAPIBase string
	FearGreedAPIBase   string
	AllowSignup        bool
	// Guaraní: BCP (Frankfurter v2) y casas de cambio.
	FrankfurterV2Base string
	DolarPyAPIBase    string
	VolpeAPIBase      string
	CriptoYaAPIBase   string
	ExchangeRefresh   time.Duration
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
		BindAddress:        bindAddress,
		User:               env("APP_USER", "JOS"),
		Password:           env("APP_PASSWORD", ""),
		CookieSecure:       strings.EqualFold(env("COOKIE_SECURE", "false"), "true"),
		DatabasePath:       env("DATABASE_PATH", "../data/market.db"),
		CoinGeckoAPIKey:    strings.TrimSpace(os.Getenv("COINGECKO_API_KEY")),
		CoinGeckoAPIBase:   strings.TrimRight(env("COINGECKO_API_BASE", "https://pro-api.coingecko.com/api/v3"), "/"),
		FrankfurterAPIBase: strings.TrimRight(env("FRANKFURTER_API_BASE", "https://api.frankfurter.dev/v1"), "/"),
		FearGreedAPIBase:   strings.TrimRight(env("FEAR_GREED_API_BASE", "https://api.alternative.me"), "/"),
		AllowSignup:        strings.EqualFold(env("ALLOW_SIGNUP", "false"), "true"),
		FrankfurterV2Base:  strings.TrimRight(env("FRANKFURTER_V2_API_BASE", "https://api.frankfurter.dev/v2"), "/"),
		DolarPyAPIBase:     strings.TrimRight(env("DOLARPY_API_BASE", "https://dolar.melizeche.com/api/1.0"), "/"),
		VolpeAPIBase:       strings.TrimRight(env("VOLPE_API_BASE", "https://cotizaciones.volpe.com.py/api"), "/"),
		CriptoYaAPIBase:    strings.TrimRight(env("CRIPTOYA_API_BASE", "https://criptoya.com/api"), "/"),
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

	retentionDays, err := positiveInt("HISTORY_RETENTION_DAYS", 14)
	if err != nil {
		return Config{}, err
	}
	cfg.HistoryRetention = time.Duration(retentionDays) * 24 * time.Hour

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

	if err := os.MkdirAll(filepath.Dir(cfg.DatabasePath), 0700); err != nil {
		return Config{}, fmt.Errorf("crear carpeta de base de datos: %w", err)
	}
	return cfg, nil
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
