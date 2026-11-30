// Package almacen guarda todo en disco, una carpeta por empresa y por comprobante:
//
//	datos/empresas/20000000001/empresa.json
//	datos/empresas/20000000001/certificado.enc            ← cifrado con AES-GCM
//	datos/empresas/20000000001/documentos/<nombre>/documento.json, <nombre>.xml, R-<nombre>.zip …
//	datos/empresas/20000000001/webhooks.json, entregas.jsonl
//
// Es un «puerto»: el resto del servidor solo conoce estos métodos. Cambiarlo por PostgreSQL no toca
// ni la firma ni SUNAT. Los secretos (certificado, clave SOL) nunca se guardan en claro.
package almacen

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"facturador/internal/certificado"
	"facturador/internal/modelo"
	"facturador/internal/sunat"
)

// ErrNoExiste se devuelve cuando no hay registro.
var ErrNoExiste = errors.New("no existe")

// Empresa es el emisor con su configuración.
type Empresa struct {
	modelo.Empresa
	TokenHash   string            `json:"token_hash"`
	Ambiente    string            `json:"ambiente"` // beta | produccion
	UsuarioSOL  string            `json:"usuario_sol"`
	ClaveSOL    string            `json:"clave_sol_cifrada"`
	Series      map[string]int    `json:"series"` // "01-F001" → último correlativo
	Lotes       map[string]int    `json:"lotes"`  // "RC-20261116" → último correlativo
	Certificado *certificado.Info `json:"certificado,omitempty"`
	Creada      time.Time         `json:"creada"`
}

// Paso es un cambio de estado en la vida de un documento.
type Paso struct {
	Fecha   time.Time `json:"fecha"`
	Estado  string    `json:"estado"`
	Detalle string    `json:"detalle,omitempty"`
}

// Error es el último error del documento.
type Error struct {
	Codigo  string `json:"codigo"`
	Mensaje string `json:"mensaje"`
}

// Documento es un comprobante con todo su ciclo de vida.
type Documento struct {
	ID           string              `json:"id"`    // nombre SUNAT: 20000000001-03-B001-25
	Clase        string              `json:"clase"` // comprobante
	Tipo         string              `json:"tipo"`
	Numero       string              `json:"numero"`
	Cliente      string              `json:"cliente,omitempty"`
	Total        float64             `json:"total"`
	Estado       string              `json:"estado"`
	Hash         string              `json:"hash,omitempty"`
	CDR          *sunat.CDR          `json:"cdr,omitempty"`
	Error        *Error              `json:"error,omitempty"`
	Intentos     int                 `json:"intentos"`
	Historial    []Paso              `json:"historial"`
	Intercambios []sunat.Intercambio `json:"intercambios,omitempty"`
	Comprobante  *modelo.Comprobante `json:"comprobante,omitempty"`
	Creado       time.Time           `json:"creado"`
	Actualizado  time.Time           `json:"actualizado"`
}

// Marcar cambia el estado y deja constancia en el historial.
func (d *Documento) Marcar(estado, detalle string) {
	d.Estado = estado
	d.Actualizado = time.Now()
	d.Historial = append(d.Historial, Paso{Fecha: d.Actualizado, Estado: estado, Detalle: detalle})
}

// Webhook es una suscripción: «avísame a esta URL cuando pase esto».
type Webhook struct {
	ID      string    `json:"id"`
	URL     string    `json:"url"`
	Eventos []string  `json:"eventos"` // ["*"] = todos
	Secreto string    `json:"secreto_cifrado"`
	Activo  bool      `json:"activo"`
	Creado  time.Time `json:"creado"`
}

// Entrega es un intento de envío de un webhook.
type Entrega struct {
	ID        string    `json:"id"`
	WebhookID string    `json:"webhook_id"`
	EventoID  string    `json:"evento_id"`
	Evento    string    `json:"evento"`
	Documento string    `json:"documento,omitempty"`
	URL       string    `json:"url"`
	Intento   int       `json:"intento"`
	Status    int       `json:"status"`
	Error     string    `json:"error,omitempty"`
	Ms        int64     `json:"ms"`
	Fecha     time.Time `json:"fecha"`
}

// Almacen guarda en un directorio.
type Almacen struct {
	dir   string
	llave []byte
	mu    sync.Mutex
}

// Abrir prepara el directorio y la llave maestra (FACTURADOR_LLAVE en base64, o datos/.llave-maestra).
func Abrir(dir string) (*Almacen, error) {
	if err := os.MkdirAll(filepath.Join(dir, "empresas"), 0o700); err != nil {
		return nil, err
	}
	a := &Almacen{dir: dir}
	if v := os.Getenv("FACTURADOR_LLAVE"); v != "" {
		k, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(k) != 32 {
			return nil, errors.New("FACTURADOR_LLAVE debe ser 32 bytes en base64")
		}
		a.llave = k
		return a, nil
	}
	ruta := filepath.Join(dir, ".llave-maestra")
	k, err := os.ReadFile(ruta)
	if errors.Is(err, os.ErrNotExist) {
		k = make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		if err := os.WriteFile(ruta, k, 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if len(k) != 32 {
		return nil, errors.New("la llave maestra está dañada")
	}
	a.llave = k
	return a, nil
}

// Cifrar protege un secreto con AES-256-GCM.
func (a *Almacen) Cifrar(datos []byte) (string, error) {
	blk, err := aes.NewCipher(a.llave)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, datos, nil)), nil
}

// Descifrar abre lo que cifró Cifrar.
func (a *Almacen) Descifrar(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(a.llave)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	if len(b) < gcm.NonceSize() {
		return nil, errors.New("secreto dañado")
	}
	return gcm.Open(nil, b[:gcm.NonceSize()], b[gcm.NonceSize():], nil)
}

// HashToken guarda solo el SHA-256 del token: si alguien roba empresa.json, no puede usarlo.
func HashToken(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

// NuevoToken genera un token de API.
func NuevoToken(prefijo string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return prefijo + base64.RawURLEncoding.EncodeToString(b)
}

// NuevoID genera un identificador corto.
func NuevoID(prefijo string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefijo + hex.EncodeToString(b)
}

var reRUC = regexp.MustCompile(`^\d{11}$`)
var reID = regexp.MustCompile(`^[0-9A-Z-]+$`)

func (a *Almacen) dirEmpresa(ruc string) (string, error) {
	if !reRUC.MatchString(ruc) {
		return "", errors.New("RUC inválido")
	}
	return filepath.Join(a.dir, "empresas", ruc), nil
}

func (a *Almacen) dirDocumento(ruc, id string) (string, error) {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return "", err
	}
	if !reID.MatchString(id) || !strings.HasPrefix(id, ruc+"-") {
		return "", errors.New("identificador de documento inválido")
	}
	return filepath.Join(d, "documentos", id), nil
}

func escribirJSON(ruta string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(ruta), 0o700); err != nil {
		return err
	}
	tmp := ruta + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, ruta) // atómico: nunca queda un JSON a medias
}

func leerJSON(ruta string, v any) error {
	b, err := os.ReadFile(ruta)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNoExiste
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// GuardarEmpresa crea o actualiza una empresa.
func (a *Almacen) GuardarEmpresa(e *Empresa) error {
	d, err := a.dirEmpresa(e.RUC)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return escribirJSON(filepath.Join(d, "empresa.json"), e)
}

// Empresa lee una empresa por RUC.
func (a *Almacen) Empresa(ruc string) (*Empresa, error) {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return nil, err
	}
	var e Empresa
	if err := leerJSON(filepath.Join(d, "empresa.json"), &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// Empresas lista todas.
func (a *Almacen) Empresas() ([]*Empresa, error) {
	ents, err := os.ReadDir(filepath.Join(a.dir, "empresas"))
	if err != nil {
		return nil, err
	}
	var out []*Empresa
	for _, en := range ents {
		if e, err := a.Empresa(en.Name()); err == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// EmpresaPorToken busca la empresa dueña del token (comparación en tiempo constante).
func (a *Almacen) EmpresaPorToken(token string) (*Empresa, error) {
	h := HashToken(token)
	es, err := a.Empresas()
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		if subtle.ConstantTimeCompare([]byte(e.TokenHash), []byte(h)) == 1 {
			return e, nil
		}
	}
	return nil, ErrNoExiste
}

// Siguiente reserva el próximo número de una serie (o de un lote del día). Nunca se repite.
func (a *Almacen) Siguiente(ruc, clave string, lote bool) (int, error) {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return 0, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var e Empresa
	if err := leerJSON(filepath.Join(d, "empresa.json"), &e); err != nil {
		return 0, err
	}
	m := &e.Series
	if lote {
		m = &e.Lotes
	}
	if *m == nil {
		*m = map[string]int{}
	}
	(*m)[clave]++
	n := (*m)[clave]
	return n, escribirJSON(filepath.Join(d, "empresa.json"), &e)
}

// GuardarCertificado guarda el PEM (certificado + llave) cifrado.
func (a *Almacen) GuardarCertificado(ruc string, pem []byte) error {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return err
	}
	c, err := a.Cifrar(pem)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(d, "certificado.enc"), []byte(c), 0o600)
}

// Certificado devuelve el PEM descifrado.
func (a *Almacen) Certificado(ruc string) ([]byte, error) {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(d, "certificado.enc"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoExiste
	}
	if err != nil {
		return nil, err
	}
	return a.Descifrar(string(b))
}

// GuardarDocumento escribe documento.json.
func (a *Almacen) GuardarDocumento(ruc string, d *Documento) error {
	dir, err := a.dirDocumento(ruc, d.ID)
	if err != nil {
		return err
	}
	return escribirJSON(filepath.Join(dir, "documento.json"), d)
}

// Documento lee un documento.
func (a *Almacen) Documento(ruc, id string) (*Documento, error) {
	dir, err := a.dirDocumento(ruc, id)
	if err != nil {
		return nil, err
	}
	var d Documento
	if err := leerJSON(filepath.Join(dir, "documento.json"), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// Existe dice si ya hay un documento con ese id.
func (a *Almacen) Existe(ruc, id string) bool {
	dir, err := a.dirDocumento(ruc, id)
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "documento.json"))
	return err == nil
}

// Documentos lista los documentos de una empresa, del más nuevo al más viejo.
func (a *Almacen) Documentos(ruc string) ([]*Documento, error) {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(filepath.Join(d, "documentos"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*Documento
	for _, en := range ents {
		if doc, err := a.Documento(ruc, en.Name()); err == nil {
			out = append(out, doc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Creado.After(out[j].Creado) })
	return out, nil
}

// GuardarArchivo guarda un archivo del documento (XML, ZIP, CDR).
func (a *Almacen) GuardarArchivo(ruc, id, nombre string, datos []byte) error {
	dir, err := a.dirDocumento(ruc, id)
	if err != nil {
		return err
	}
	if strings.ContainsAny(nombre, `/\`) {
		return errors.New("nombre de archivo inválido")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, nombre), datos, 0o600)
}

// Archivo lee un archivo del documento.
func (a *Almacen) Archivo(ruc, id, nombre string) ([]byte, error) {
	dir, err := a.dirDocumento(ruc, id)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(nombre, `/\`) {
		return nil, errors.New("nombre de archivo inválido")
	}
	b, err := os.ReadFile(filepath.Join(dir, nombre))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoExiste
	}
	return b, err
}

// Webhooks lista las suscripciones.
func (a *Almacen) Webhooks(ruc string) ([]Webhook, error) {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return nil, err
	}
	var w []Webhook
	if err := leerJSON(filepath.Join(d, "webhooks.json"), &w); err != nil && !errors.Is(err, ErrNoExiste) {
		return nil, err
	}
	return w, nil
}

// GuardarWebhooks reemplaza la lista.
func (a *Almacen) GuardarWebhooks(ruc string, w []Webhook) error {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return escribirJSON(filepath.Join(d, "webhooks.json"), w)
}

// RegistrarEntrega agrega una línea al registro de entregas.
func (a *Almacen) RegistrarEntrega(ruc string, e Entrega) error {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(e)
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(d, "entregas.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s\n", b)
	return err
}

// Entregas devuelve las últimas n entregas (las más nuevas primero).
func (a *Almacen) Entregas(ruc string, n int) ([]Entrega, error) {
	d, err := a.dirEmpresa(ruc)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(d, "entregas.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var todas []Entrega
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e Entrega
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			todas = append(todas, e)
		}
	}
	out := make([]Entrega, 0, n)
	for i := len(todas) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, todas[i])
	}
	return out, nil
}
