// Comando simulador: levanta una Bot API de Telegram y un servicio de Web Push
// falsos para probar las alertas en local sin crear cuentas de terceros.
//
//	cd backend && go run ./cmd/simulador
//
// Después arrancá el servidor con las variables que imprime. Para simular que
// una persona le escribe al bot:
//
//	curl -X POST localhost:9200/_sim/send -d '{"chat_id":1,"username":"ana","text":"/start CODIGO"}'
//
// Lo que mandó el bot está en GET localhost:9200/_sim/messages y los avisos
// push descifrados, en GET localhost:9100/_sim/messages.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"agente-hadoken/backend/internal/notify/notifytest"
)

func main() {
	telegramAddr := flag.String("telegram", "127.0.0.1:9200", "dirección de la Bot API simulada")
	pushAddr := flag.String("push", "127.0.0.1:9100", "dirección del servicio de push simulado")
	flag.Parse()

	bot := notifytest.NewTelegram("000000:simulado", "hadouken_simulado_bot")
	push := notifytest.NewPush()
	errs := make(chan error, 2)
	serve := func(addr string, handler http.Handler) {
		server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
		errs <- server.ListenAndServe()
	}
	go serve(*telegramAddr, bot)
	go serve(*pushAddr, push)

	fmt.Println("Simulador listo. Arrancá el backend con:")
	fmt.Println("  TELEGRAM_BOT_TOKEN=000000:simulado")
	fmt.Println("  TELEGRAM_API_BASE=http://" + *telegramAddr)
	fmt.Println("  WEB_PUSH_EXTRA_HOSTS=" + *pushAddr)
	fmt.Println("  (y claves VAPID de go run ./cmd/vapid con VAPID_SUBJECT=mailto:...)")
	fmt.Println("Suscripción push simulada: GET http://" + *pushAddr + "/_sim/subscription")
	if err := <-errs; err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
