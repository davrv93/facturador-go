// Package eventos es el «emisor de status»: cada cambio de estado de un documento se publica aquí,
// y de aquí salen hacia el navegador (Server-Sent Events) y hacia las tiendas (webhooks).
// Publicar no espera a nadie: si un suscriptor va lento, pierde eventos en vez de frenar la emisión.
package eventos

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// Tipos de evento.
const (
	Registrado = "comprobante.registrado"
	Firmado    = "comprobante.firmado"
	Enviado    = "comprobante.enviado"
	Aceptado   = "comprobante.aceptado"
	Observado  = "comprobante.observado"
	Rechazado  = "comprobante.rechazado"
	Fallido    = "comprobante.error"
	Pendiente  = "comprobante.pendiente" // SUNAT no respondió: se reintenta solo
	Anulado    = "comprobante.anulado"
	Prueba     = "webhook.prueba"
)

// Evento es un cambio publicado.
type Evento struct {
	ID    string    `json:"id"`
	Tipo  string    `json:"tipo"`
	RUC   string    `json:"ruc"`
	Fecha time.Time `json:"fecha"`
	Datos any       `json:"datos"`
}

// Nuevo arma un evento con id y fecha.
func Nuevo(tipo, ruc string, datos any) Evento {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return Evento{ID: "evt_" + hex.EncodeToString(b), Tipo: tipo, RUC: ruc, Fecha: time.Now(), Datos: datos}
}

// Bus reparte eventos a los suscriptores.
type Bus struct {
	mu   sync.Mutex
	subs map[int]chan Evento
	sig  int
}

// NuevoBus crea un bus vacío.
func NuevoBus() *Bus { return &Bus{subs: map[int]chan Evento{}} }

// Publicar reparte el evento sin bloquear.
func (b *Bus) Publicar(e Evento) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ch := range b.subs {
		select {
		case ch <- e:
		default: // suscriptor lento: se salta
		}
	}
}

// Suscribir devuelve un canal con los eventos y una función para darse de baja.
func (b *Bus) Suscribir() (<-chan Evento, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sig++
	id := b.sig
	ch := make(chan Evento, 64)
	b.subs[id] = ch
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
	}
}
