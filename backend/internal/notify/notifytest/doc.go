// Package notifytest simula los servicios externos de los avisos para probar
// sin cuentas de terceros: la Bot API de Telegram y un servicio de Web Push.
// Cada simulador sigue la documentación oficial del servicio (códigos de
// respuesta, validaciones y límites) para que una prueba que pasa acá pase
// también contra el servicio real. Lo usan las pruebas y cmd/simulador.
package notifytest
