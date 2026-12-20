package notify_test

import (
	"crypto/ecdh"
	"encoding/base64"
	"testing"

	"agente-hadoken/backend/internal/notify"
)

// TestDecryptRFC8291Vector descifra el ejemplo del apéndice A de RFC 8291:
// confirma que la derivación de claves sigue el estándar (no solo que Encrypt
// y Decrypt coinciden entre sí).
func TestDecryptRFC8291Vector(t *testing.T) {
	dec := base64.RawURLEncoding.DecodeString
	uaPrivate, _ := dec("q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94")
	auth, _ := dec("BTBZMqHH6r4Tts7J_aSIgg")
	body, _ := dec("DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN")
	key, err := ecdh.P256().NewPrivateKey(uaPrivate)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := notify.Decrypt(body, key, auth)
	if err != nil {
		t.Fatalf("Decrypt() error = %v", err)
	}
	if string(plain) != "When I grow up, I want to be a watermelon" {
		t.Fatalf("Decrypt() = %q", plain)
	}
}
