// Package sunat habla con los servicios SOAP de SUNAT (billService):
//
//   - sendBill: factura, boleta o nota. Síncrono: devuelve el CDR (constancia de recepción) al instante.
//   - sendSummary: resumen diario (RC) o baja (RA). Asíncrono: devuelve un ticket.
//   - getStatus: consulta un ticket. 98 = en proceso; 0 = aceptado; 99 = con errores (ambos traen CDR).
//
// El archivo viaja comprimido en ZIP y en base64. La identidad va en la cabecera WS-Security con el
// usuario SOL: RUC + usuario (en beta, RUC + MODDATOS y clave moddatos).
package sunat

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Endpoints de facturación electrónica.
const (
	BetaFE       = "https://e-beta.sunat.gob.pe/ol-ti-itcpfegem-beta/billService"
	ProduccionFE = "https://e-factura.sunat.gob.pe/ol-ti-itcpfegem/billService"
)

// Cliente envía comprobantes a un endpoint con un usuario SOL.
type Cliente struct {
	Endpoint string
	Usuario  string // RUC + usuario SOL, p. ej. 20000000001MODDATOS
	Clave    string
	HTTP     *http.Client
}

// NuevoCliente arma un cliente con tiempo de espera razonable.
func NuevoCliente(endpoint, ruc, usuarioSOL, claveSOL string) *Cliente {
	return &Cliente{Endpoint: endpoint, Usuario: ruc + usuarioSOL, Clave: claveSOL,
		HTTP: &http.Client{Timeout: 45 * time.Second}}
}

// Fault es un error SOAP de SUNAT: «soap-env:Client.1033» + mensaje.
type Fault struct {
	Codigo  string `json:"codigo"` // solo los dígitos: 1033
	Crudo   string `json:"crudo"`  // tal como vino: soap-env:Client.1033
	Mensaje string `json:"mensaje"`
}

func (f *Fault) Error() string { return "SUNAT " + f.Codigo + ": " + f.Mensaje }

// Intercambio guarda lo que se mandó y lo que volvió (sin la clave), para mostrarlo en el visor.
type Intercambio struct {
	Operacion  string        `json:"operacion"`
	Endpoint   string        `json:"endpoint"`
	Solicitud  string        `json:"solicitud"`
	Respuesta  string        `json:"respuesta"`
	HTTPStatus int           `json:"http_status"`
	Duracion   time.Duration `json:"duracion_ns"`
}

// RespuestaBill es lo que devuelve sendBill.
type RespuestaBill struct {
	CdrZip      []byte
	CDR         *CDR
	Fault       *Fault
	Intercambio Intercambio
}

// RespuestaTicket es lo que devuelve getStatus.
type RespuestaTicket struct {
	Codigo      string // 0, 98, 99
	CdrZip      []byte
	CDR         *CDR
	Fault       *Fault
	Intercambio Intercambio
}

// Zip comprime el XML como lo espera SUNAT: NOMBRE.zip con NOMBRE.xml dentro, y nada más.
// (El manual del programador menciona una carpeta «dummy» para resúmenes: SUNAT hoy la lee como si
// fuera el XML y responde 0160 «archivo vacío». Greenter tampoco la pone.)
func Zip(nombre string, contenido []byte) ([]byte, error) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.CreateHeader(&zip.FileHeader{Name: nombre + ".xml", Method: zip.Deflate, Modified: time.Now()})
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(contenido); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// EnviarComprobante: sendBill.
func (c *Cliente) EnviarComprobante(ctx context.Context, nombre string, xmlFirmado []byte) (*RespuestaBill, error) {
	z, err := Zip(nombre, xmlFirmado)
	if err != nil {
		return nil, err
	}
	cuerpo := `<ser:sendBill><fileName>` + nombre + `.zip</fileName><contentFile>` +
		base64.StdEncoding.EncodeToString(z) + `</contentFile></ser:sendBill>`
	crudo, inter, err := c.llamar(ctx, "sendBill", cuerpo)
	r := &RespuestaBill{Intercambio: inter}
	if err != nil {
		return r, err
	}
	if f := leerFault(crudo); f != nil {
		r.Fault = f
		return r, nil
	}
	b64 := valor(crudo, "applicationResponse")
	if b64 == "" {
		return r, errors.New("SUNAT no devolvió el CDR (applicationResponse vacío)")
	}
	if r.CdrZip, err = base64.StdEncoding.DecodeString(b64); err != nil {
		return r, fmt.Errorf("CDR en base64 inválido: %w", err)
	}
	r.CDR, err = LeerCDR(r.CdrZip)
	return r, err
}

// EnviarResumen: sendSummary (resumen diario o baja). Devuelve el ticket.
// El servidor NO lo usa: va por la cola asíncrona de SUNAT (sendSummary + ticket), y el 16-11-2026 beta
// respondía 0135 «No se pudo encolar el pedido» a todos, también a Greenter. Las boletas se envían
// una por una y se anula con nota de crédito. Queda aquí como parte del port de Greenter.
func (c *Cliente) EnviarResumen(ctx context.Context, nombre string, xmlFirmado []byte) (string, *Fault, Intercambio, error) {
	z, err := Zip(nombre, xmlFirmado)
	if err != nil {
		return "", nil, Intercambio{}, err
	}
	cuerpo := `<ser:sendSummary><fileName>` + nombre + `.zip</fileName><contentFile>` +
		base64.StdEncoding.EncodeToString(z) + `</contentFile></ser:sendSummary>`
	crudo, inter, err := c.llamar(ctx, "sendSummary", cuerpo)
	if err != nil {
		return "", nil, inter, err
	}
	if f := leerFault(crudo); f != nil {
		return "", f, inter, nil
	}
	t := valor(crudo, "ticket")
	if t == "" {
		return "", nil, inter, errors.New("SUNAT no devolvió ticket")
	}
	return t, nil, inter, nil
}

// ConsultarTicket: getStatus.
func (c *Cliente) ConsultarTicket(ctx context.Context, ticket string) (*RespuestaTicket, error) {
	crudo, inter, err := c.llamar(ctx, "getStatus", `<ser:getStatus><ticket>`+ticket+`</ticket></ser:getStatus>`)
	r := &RespuestaTicket{Intercambio: inter}
	if err != nil {
		return r, err
	}
	if f := leerFault(crudo); f != nil {
		r.Fault = f
		return r, nil
	}
	r.Codigo = valor(crudo, "statusCode")
	if b64 := valor(crudo, "content"); b64 != "" {
		if z, err := base64.StdEncoding.DecodeString(b64); err == nil && len(z) > 0 {
			r.CdrZip = z
			if cdr, err := LeerCDR(z); err == nil {
				r.CDR = cdr
			}
		}
	}
	return r, nil
}

func (c *Cliente) sobre(cuerpo string, clave string) string {
	return `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ser="http://service.sunat.gob.pe" ` +
		`xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd">` +
		`<soapenv:Header><wsse:Security><wsse:UsernameToken><wsse:Username>` + escapar(c.Usuario) + `</wsse:Username>` +
		`<wsse:Password Type="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordText">` +
		escapar(clave) + `</wsse:Password></wsse:UsernameToken></wsse:Security></soapenv:Header>` +
		`<soapenv:Body>` + cuerpo + `</soapenv:Body></soapenv:Envelope>`
}

var reB64 = regexp.MustCompile(`(<contentFile>|<content>|<applicationResponse>)([A-Za-z0-9+/=]{120})[A-Za-z0-9+/=]+`)

// recortar acorta el base64 para mostrarlo (el ZIP completo no le sirve a nadie en pantalla).
func recortar(s string) string { return reB64.ReplaceAllString(s, "$1$2…") }

func (c *Cliente) llamar(ctx context.Context, operacion, cuerpo string) (string, Intercambio, error) {
	inter := Intercambio{Operacion: operacion, Endpoint: c.Endpoint,
		Solicitud: recortar(c.sobre(cuerpo, "••••••••"))}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, strings.NewReader(c.sobre(cuerpo, c.Clave)))
	if err != nil {
		return "", inter, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", "urn:"+operacion)
	if err := esperarTurno(ctx); err != nil {
		return "", inter, err
	}
	t0 := time.Now()
	res, err := c.HTTP.Do(req)
	inter.Duracion = time.Since(t0)
	if err != nil {
		return "", inter, fmt.Errorf("no se pudo conectar con SUNAT: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 20<<20))
	inter.HTTPStatus = res.StatusCode
	inter.Respuesta = recortar(string(b))
	if err != nil {
		return "", inter, err
	}
	// SUNAT responde los Fault con HTTP 500: no es un error de red, es una respuesta.
	if res.StatusCode != 200 && !strings.Contains(string(b), "Fault") {
		return "", inter, fmt.Errorf("SUNAT respondió HTTP %d: %.300s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	return string(b), inter, nil
}

// Turno espacia las llamadas a SUNAT (al menos 1,2 s entre una y otra). Beta comparte el usuario
// MODDATOS entre miles de personas y responde 401 si se le insiste; producción también limita.
var (
	turnoMu   sync.Mutex
	turnoProx time.Time
	Espacio   = 1200 * time.Millisecond
)

func esperarTurno(ctx context.Context) error {
	turnoMu.Lock()
	ahora := time.Now()
	espera := time.Duration(0)
	if turnoProx.After(ahora) {
		espera = turnoProx.Sub(ahora)
	}
	turnoProx = ahora.Add(espera + Espacio)
	turnoMu.Unlock()
	if espera == 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(espera):
		return nil
	}
}

// Transitorio dice si un código de SUNAT es una falla pasajera de SUNAT (vale la pena reintentar).
func Transitorio(codigo string) bool {
	switch strings.TrimLeft(codigo, "0") {
	case "", "100", "109", "130", "131", "135", "200":
		return true
	}
	return false
}

var reDigitos = regexp.MustCompile(`\d+`)

func leerFault(s string) *Fault {
	if !strings.Contains(s, "Fault>") {
		return nil
	}
	f := &Fault{Crudo: valor(s, "faultcode"), Mensaje: valor(s, "faultstring")}
	f.Codigo = reDigitos.FindString(f.Crudo)
	if f.Codigo == "" {
		f.Codigo = reDigitos.FindString(f.Mensaje)
	}
	if m := Mensaje(f.Codigo); m != "" && (f.Mensaje == "" || f.Mensaje == f.Codigo) {
		f.Mensaje = m
	}
	return f
}

// valor busca el texto del primer elemento con ese nombre local, sin importar el prefijo.
func valor(s, local string) string {
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		t, err := d.Token()
		if err != nil {
			return ""
		}
		if se, ok := t.(xml.StartElement); ok && se.Name.Local == local {
			var v string
			if err := d.DecodeElement(&v, &se); err != nil {
				return ""
			}
			return strings.TrimSpace(v)
		}
	}
}

func escapar(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
