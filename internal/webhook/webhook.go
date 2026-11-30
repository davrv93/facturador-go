// Package webhook avisa a la tienda cuando cambia el estado de un comprobante: un POST con JSON a la
// URL que la tienda registró. Cada aviso va firmado con HMAC-SHA256 y el secreto del webhook, para que
// la tienda compruebe que viene de este servidor y no de un impostor. Si la tienda no responde 2xx,
// se reintenta con espera creciente (1 s, 5 s, 25 s).
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"facturador/internal/almacen"
	"facturador/internal/eventos"
)

// Cabeceras que lleva cada aviso.
const (
	CabEvento  = "X-Facturador-Evento"
	CabEntrega = "X-Facturador-Entrega"
	CabFecha   = "X-Facturador-Fecha"
	CabFirma   = "X-Facturador-Firma"
	CabWebhook = "X-Facturador-Webhook"
)

// Firmar calcula la firma: HMAC-SHA256(secreto, fecha + "." + cuerpo). Incluir la fecha impide que
// alguien reenvíe un aviso viejo capturado (ataque de repetición).
func Firmar(secreto, fecha string, cuerpo []byte) string {
	m := hmac.New(sha256.New, []byte(secreto))
	m.Write([]byte(fecha + "."))
	m.Write(cuerpo)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Verificar es lo que hace la tienda al recibir: recalcula y compara en tiempo constante, y descarta
// avisos de más de 5 minutos.
func Verificar(secreto, fecha, firma string, cuerpo []byte) bool {
	t, err := strconv.ParseInt(fecha, 10, 64)
	if err != nil || time.Since(time.Unix(t, 0)).Abs() > 5*time.Minute {
		return false
	}
	return hmac.Equal([]byte(Firmar(secreto, fecha, cuerpo)), []byte(firma))
}

// Despachador escucha el bus y entrega los avisos.
type Despachador struct {
	Alm        *almacen.Almacen
	HTTP       *http.Client
	Reintentos []time.Duration
}

// Nuevo crea un despachador con reintentos 1 s, 5 s, 25 s.
func Nuevo(a *almacen.Almacen) *Despachador {
	return &Despachador{Alm: a, HTTP: &http.Client{Timeout: 10 * time.Second},
		Reintentos: []time.Duration{time.Second, 5 * time.Second, 25 * time.Second}}
}

// Escuchar entrega cada evento del bus a los webhooks suscritos (hasta que ctx termine).
func (d *Despachador) Escuchar(ctx context.Context, bus *eventos.Bus) {
	ch, baja := bus.Suscribir()
	defer baja()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.Tipo == eventos.Prueba {
				continue // la prueba se entrega directo con Probar
			}
			ws, err := d.Alm.Webhooks(ev.RUC)
			if err != nil {
				continue
			}
			for _, w := range ws {
				if w.Activo && suscrito(w.Eventos, ev.Tipo) {
					go d.Entregar(ctx, ev, w)
				}
			}
		}
	}
}

func suscrito(lista []string, tipo string) bool {
	for _, e := range lista {
		if e == "*" || e == tipo || (strings.HasSuffix(e, ".*") && strings.HasPrefix(tipo, strings.TrimSuffix(e, "*"))) {
			return true
		}
	}
	return false
}

// Entregar envía un evento a un webhook con reintentos y registra cada intento.
func (d *Despachador) Entregar(ctx context.Context, ev eventos.Evento, w almacen.Webhook) almacen.Entrega {
	secreto, err := d.Alm.Descifrar(w.Secreto)
	if err != nil {
		log.Printf("webhook %s: secreto ilegible: %v", w.ID, err)
		return almacen.Entrega{}
	}
	cuerpo, _ := json.Marshal(ev)
	entregaID := almacen.NuevoID("ent_")
	doc := ""
	if m, ok := ev.Datos.(map[string]any); ok {
		doc, _ = m["id"].(string)
	}
	var ultima almacen.Entrega
	for intento := 1; intento <= len(d.Reintentos)+1; intento++ {
		fecha := strconv.FormatInt(time.Now().Unix(), 10)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(cuerpo))
		if err != nil {
			return ultima
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "facturador-go/1.0")
		req.Header.Set(CabEvento, ev.Tipo)
		req.Header.Set(CabEntrega, entregaID)
		req.Header.Set(CabFecha, fecha)
		req.Header.Set(CabWebhook, w.ID)
		req.Header.Set(CabFirma, Firmar(string(secreto), fecha, cuerpo))
		t0 := time.Now()
		res, err := d.HTTP.Do(req)
		ultima = almacen.Entrega{ID: entregaID, WebhookID: w.ID, EventoID: ev.ID, Evento: ev.Tipo, Documento: doc,
			URL: w.URL, Intento: intento, Ms: time.Since(t0).Milliseconds(), Fecha: time.Now()}
		if err != nil {
			ultima.Error = err.Error()
		} else {
			res.Body.Close()
			ultima.Status = res.StatusCode
			if res.StatusCode < 200 || res.StatusCode > 299 {
				ultima.Error = fmt.Sprintf("la tienda respondió HTTP %d", res.StatusCode)
			}
		}
		_ = d.Alm.RegistrarEntrega(ev.RUC, ultima)
		if ultima.Error == "" || intento > len(d.Reintentos) {
			return ultima
		}
		select {
		case <-ctx.Done():
			return ultima
		case <-time.After(d.Reintentos[intento-1]):
		}
	}
	return ultima
}
