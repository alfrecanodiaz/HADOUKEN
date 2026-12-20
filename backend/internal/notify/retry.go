package notify

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// RetryAfterError indica que el servicio pidió esperar antes de reintentar:
// HTTP 429 con Retry-After en Web Push (RFC 8030 § 8.4) o error 429 con
// parameters.retry_after en la Bot API de Telegram.
type RetryAfterError struct {
	Service string
	After   time.Duration
}

func (e *RetryAfterError) Error() string {
	return fmt.Sprintf("%s pidió esperar %d s", e.Service, int(e.After.Seconds()))
}

// MaxRetryWait es la espera más larga que se acepta para reintentar en el
// momento. Si el servicio pide más, el aviso queda con error en el historial:
// la evaluación corre dentro del lock de los workers y no conviene frenarla.
const MaxRetryWait = 5 * time.Second

// Retry corre send y, si el servicio pide esperar hasta MaxRetryWait, espera y
// prueba una sola vez más. Lo usan los dos canales.
func Retry(ctx context.Context, send func() error) error {
	err := send()
	retry, ok := err.(*RetryAfterError)
	if !ok || retry.After > MaxRetryWait {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(retry.After):
	}
	return send()
}

// retryAfterHeader lee Retry-After en segundos (RFC 9110 § 10.2.3). Sin
// cabecera o con una fecha, toma un minuto: no se reintenta en el momento.
func retryAfterHeader(header http.Header) time.Duration {
	if seconds, err := strconv.Atoi(header.Get("Retry-After")); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second
	}
	return time.Minute
}
