// Comando vapid: genera un par de claves VAPID para Web Push.
//
//	cd backend && go run ./cmd/vapid
//
// Copiá las dos líneas al .env (o a las variables del servicio). La privada no
// se comparte ni se sube al repositorio.
package main

import (
	"fmt"
	"os"

	"agente-hadoken/backend/internal/notify"
)

func main() {
	publicKey, privateKey, err := notify.GenerateVAPID()
	if err != nil {
		fmt.Fprintln(os.Stderr, "no se pudieron generar las claves:", err)
		os.Exit(1)
	}
	fmt.Println("VAPID_PUBLIC_KEY=" + publicKey)
	fmt.Println("VAPID_PRIVATE_KEY=" + privateKey)
}
