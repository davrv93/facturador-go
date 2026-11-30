// Package servicio orquesta la vida de un comprobante. Es el único lugar que conoce el orden:
//
//	registrar → validar → numerar → XML UBL → firmar → guardar → ZIP + SOAP → CDR → estado → eventos
//
// Cada paso deja rastro en el historial del documento y publica un evento. Todo es síncrono: no se usa
// la cola de SUNAT (sendSummary). Las boletas van una por una con sendBill y se anula con nota de
// crédito (motivo 01). El único trabajo en segundo plano es reintentar cuando SUNAT no responde.
package servicio

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"facturador/internal/almacen"
	"facturador/internal/certificado"
	"facturador/internal/eventos"
	"facturador/internal/firma"
	"facturador/internal/modelo"
	"facturador/internal/sunat"
	"facturador/internal/ubl"
	"facturador/internal/xmlc"
)

// Estados de un documento.
const (
	EstRegistrado = "registrado"
	EstFirmado    = "firmado"
	EstEnviando   = "enviando"
	EstPendEnvio  = "pendiente_envio" // SUNAT no respondió: se reintenta solo
	EstAceptado   = "aceptado"
	EstObservado  = "observado"
	EstRechazado  = "rechazado"
	EstError      = "error"
	EstAnulado    = "anulado" // anulado con una nota de crédito aceptada
	MaxReintentos = 8
)

// ErrValidacion trae la lista de problemas del comprobante.
type ErrValidacion struct{ Problemas []string }

func (e *ErrValidacion) Error() string {
	return "comprobante inválido: " + strings.Join(e.Problemas, "; ")
}

// ErrDuplicado indica que ese número ya existe.
var ErrDuplicado = errors.New("ya existe un comprobante con ese número")

// Servicio reúne las piezas.
type Servicio struct {
	Alm       *almacen.Almacen
	Bus       *eventos.Bus
	Endpoints map[string]string // ambiente → URL
	certs     sync.Map          // ruc → *certificado.Certificado
	candados  sync.Map          // id → *sync.Mutex (un envío a la vez por documento)
}

// Nuevo crea el servicio con los endpoints oficiales.
func Nuevo(a *almacen.Almacen, b *eventos.Bus) *Servicio {
	return &Servicio{Alm: a, Bus: b, Endpoints: map[string]string{"beta": sunat.BetaFE, "produccion": sunat.ProduccionFE}}
}

func (s *Servicio) candado(id string) *sync.Mutex {
	m, _ := s.candados.LoadOrStore(id, &sync.Mutex{})
	return m.(*sync.Mutex)
}

// ---------- Empresa y certificado ----------

// CrearEmpresa registra un emisor y devuelve su token de API (se muestra una sola vez).
func (s *Servicio) CrearEmpresa(e modelo.Empresa, ambiente, usuarioSOL, claveSOL string) (*almacen.Empresa, string, error) {
	if _, err := s.Alm.Empresa(e.RUC); err == nil {
		return nil, "", fmt.Errorf("la empresa %s ya existe", e.RUC)
	}
	if ambiente != "beta" && ambiente != "produccion" {
		return nil, "", errors.New("ambiente: beta o produccion")
	}
	if strings.TrimSpace(e.RazonSocial) == "" {
		return nil, "", errors.New("falta la razón social")
	}
	if e.Direccion.CodigoPais == "" {
		e.Direccion.CodigoPais = "PE"
	}
	if e.Direccion.CodLocal == "" {
		e.Direccion.CodLocal = "0000"
	}
	clave, err := s.Alm.Cifrar([]byte(claveSOL))
	if err != nil {
		return nil, "", err
	}
	token := almacen.NuevoToken("fgo_")
	reg := &almacen.Empresa{Empresa: e, TokenHash: almacen.HashToken(token), Ambiente: ambiente,
		UsuarioSOL: usuarioSOL, ClaveSOL: clave, Series: map[string]int{}, Lotes: map[string]int{}, Creada: time.Now()}
	return reg, token, s.Alm.GuardarEmpresa(reg)
}

// CambiarCertificado acepta un .pfx/.p12 (con clave) o un .pem, lo valida y lo guarda cifrado.
func (s *Servicio) CambiarCertificado(emp *almacen.Empresa, datos []byte, clave string) (*certificado.Info, error) {
	c, err := certificado.Cargar(datos, clave)
	if err != nil {
		return nil, err
	}
	info := c.Info()
	if !info.Vigente {
		return nil, fmt.Errorf("el certificado no está vigente (válido del %s al %s)",
			info.Desde.Format("02-01-2006"), info.Hasta.Format("02-01-2006"))
	}
	if emp.Ambiente == "produccion" && info.Autofirmado {
		return nil, errors.New("en producción el certificado debe emitirlo una entidad acreditada, no ser autofirmado")
	}
	if info.RUC != "" && info.RUC != emp.RUC && emp.Ambiente == "produccion" {
		return nil, fmt.Errorf("el certificado es del RUC %s, no del %s", info.RUC, emp.RUC)
	}
	return s.guardarCert(emp, c, info)
}

// UsarCertificadoPrueba instala el certificado de prueba (solo en beta).
func (s *Servicio) UsarCertificadoPrueba(emp *almacen.Empresa) (*certificado.Info, error) {
	if emp.Ambiente != "beta" {
		return nil, errors.New("el certificado de prueba solo sirve en el ambiente beta")
	}
	c, err := certificado.Prueba()
	if err != nil {
		return nil, err
	}
	return s.guardarCert(emp, c, c.Info())
}

func (s *Servicio) guardarCert(emp *almacen.Empresa, c *certificado.Certificado, info certificado.Info) (*certificado.Info, error) {
	if err := s.Alm.GuardarCertificado(emp.RUC, c.PEM()); err != nil {
		return nil, err
	}
	actual, err := s.Alm.Empresa(emp.RUC)
	if err != nil {
		return nil, err
	}
	actual.Certificado = &info
	if err := s.Alm.GuardarEmpresa(actual); err != nil {
		return nil, err
	}
	s.certs.Store(emp.RUC, c)
	*emp = *actual
	return &info, nil
}

func (s *Servicio) certificado(ruc string) (*certificado.Certificado, error) {
	if c, ok := s.certs.Load(ruc); ok {
		return c.(*certificado.Certificado), nil
	}
	pem, err := s.Alm.Certificado(ruc)
	if errors.Is(err, almacen.ErrNoExiste) {
		return nil, errors.New("la empresa no tiene certificado: súbelo o usa el de prueba")
	}
	if err != nil {
		return nil, err
	}
	c, err := certificado.DesdePEM(pem)
	if err != nil {
		return nil, err
	}
	s.certs.Store(ruc, c)
	return c, nil
}

func (s *Servicio) cliente(emp *almacen.Empresa) (*sunat.Cliente, error) {
	clave, err := s.Alm.Descifrar(emp.ClaveSOL)
	if err != nil {
		return nil, errors.New("no se pudo leer la clave SOL")
	}
	url := s.Endpoints[emp.Ambiente]
	if url == "" {
		return nil, errors.New("ambiente desconocido")
	}
	return sunat.NuevoCliente(url, emp.RUC, emp.UsuarioSOL, string(clave)), nil
}

// ---------- Comprobantes ----------

// Emitir valida, numera, arma el XML, lo firma y lo guarda. Si enviar es true, lo manda a SUNAT.
func (s *Servicio) Emitir(ctx context.Context, emp *almacen.Empresa, c *modelo.Comprobante, enviar bool) (*almacen.Documento, error) {
	c.Serie = strings.ToUpper(strings.TrimSpace(c.Serie))
	c.Completar()
	// Primero se valida con un correlativo provisional: un comprobante inválido no gasta número.
	provisional := c.Correlativo == 0
	if provisional {
		c.Correlativo = 1
	}
	if p := c.Validar(); len(p) > 0 {
		return nil, &ErrValidacion{Problemas: p}
	}
	if provisional {
		n, err := s.Alm.Siguiente(emp.RUC, c.Tipo+"-"+c.Serie, false)
		if err != nil {
			return nil, err
		}
		c.Correlativo = n
	}
	id := c.Nombre(emp.RUC)
	if s.Alm.Existe(emp.RUC, id) {
		return nil, ErrDuplicado
	}
	d := &almacen.Documento{ID: id, Clase: "comprobante", Tipo: c.Tipo, Numero: c.Numero(),
		Cliente: c.Cliente.RazonSocial, Total: c.Total, Comprobante: c, Creado: time.Now()}
	d.Marcar(EstRegistrado, fmt.Sprintf("%s %s por %s %.2f", modelo.NombreTipo(c.Tipo), d.Numero, c.Moneda, c.Total))
	s.publicar(eventos.Registrado, emp, d)

	var raiz *xmlc.Nodo
	if c.Tipo == modelo.NotaCredito {
		raiz = ubl.NotaCredito(emp.Empresa, c)
	} else {
		raiz = ubl.Factura(emp.Empresa, c)
	}
	if err := s.firmarYGuardar(emp, d, raiz); err != nil {
		return d, err
	}
	if enviar {
		return s.Enviar(ctx, emp, d.ID)
	}
	return d, nil
}

func (s *Servicio) firmarYGuardar(emp *almacen.Empresa, d *almacen.Documento, raiz *xmlc.Nodo) error {
	cert, err := s.certificado(emp.RUC)
	if err != nil {
		d.Error = &almacen.Error{Codigo: "CERT", Mensaje: err.Error()}
		d.Marcar(EstError, err.Error())
		_ = s.Alm.GuardarDocumento(emp.RUC, d)
		s.publicar(eventos.Fallido, emp, d)
		return err
	}
	r, err := firma.Firmar(raiz, cert, ubl.IDFirma)
	if err != nil {
		return err
	}
	d.Hash = r.Hash
	if err := s.Alm.GuardarArchivo(emp.RUC, d.ID, d.ID+".xml", r.XML); err != nil {
		return err
	}
	d.Marcar(EstFirmado, "firmado con el certificado "+cert.Cert.Subject.CommonName+" · hash "+r.Hash)
	if err := s.Alm.GuardarDocumento(emp.RUC, d); err != nil {
		return err
	}
	s.publicar(eventos.Firmado, emp, d)
	return nil
}

// Enviar manda (o reenvía) un comprobante con sendBill y procesa el CDR.
func (s *Servicio) Enviar(ctx context.Context, emp *almacen.Empresa, id string) (*almacen.Documento, error) {
	m := s.candado(id)
	m.Lock()
	defer m.Unlock()
	d, err := s.Alm.Documento(emp.RUC, id)
	if err != nil {
		return nil, err
	}
	switch d.Estado {
	case EstAceptado, EstObservado, EstRechazado, EstAnulado:
		return d, fmt.Errorf("el comprobante ya fue procesado por SUNAT (%s)", d.Estado)
	}
	xml, err := s.Alm.Archivo(emp.RUC, id, id+".xml")
	if err != nil {
		return d, errors.New("el comprobante no tiene XML firmado")
	}
	cli, err := s.cliente(emp)
	if err != nil {
		return d, err
	}
	zip, _ := sunat.Zip(id, xml)
	_ = s.Alm.GuardarArchivo(emp.RUC, id, id+".zip", zip)
	d.Intentos++
	d.Marcar(EstEnviando, fmt.Sprintf("sendBill a %s (intento %d)", emp.Ambiente, d.Intentos))
	_ = s.Alm.GuardarDocumento(emp.RUC, d)
	s.publicar(eventos.Enviado, emp, d)

	r, err := cli.EnviarComprobante(ctx, id, xml)
	if r != nil {
		d.Intercambios = ultimos(append(d.Intercambios, r.Intercambio), 4)
	}
	switch {
	case err != nil:
		d.Error = nil
		s.fallaPasajera(emp, d, "SUNAT no respondió: "+err.Error())
	case r.Fault != nil:
		s.procesarFault(emp, d, r.Fault)
	default:
		_ = s.Alm.GuardarArchivo(emp.RUC, id, "R-"+id+".zip", r.CdrZip)
		_ = s.Alm.GuardarArchivo(emp.RUC, id, "R-"+id+".xml", r.CDR.XML)
		s.procesarCDR(emp, d, r.CDR)
	}
	return d, s.Alm.GuardarDocumento(emp.RUC, d)
}

// fallaPasajera deja el documento para reintentar. Conserva el código de SUNAT si lo hubo (0135…);
// si fue la red, el código es RED.
func (s *Servicio) fallaPasajera(emp *almacen.Empresa, d *almacen.Documento, msg string) {
	if d.Error == nil || d.Error.Codigo == "" {
		d.Error = &almacen.Error{Codigo: "RED", Mensaje: msg}
	}
	d.Error.Mensaje = msg
	if d.Intentos >= MaxReintentos {
		d.Marcar(EstError, msg+" · se agotaron los reintentos")
		s.publicar(eventos.Fallido, emp, d)
		return
	}
	d.Marcar(EstPendEnvio, msg+" · se reintentará solo")
	s.publicar(eventos.Pendiente, emp, d)
}

func (s *Servicio) procesarFault(emp *almacen.Empresa, d *almacen.Documento, f *sunat.Fault) {
	d.Error = &almacen.Error{Codigo: f.Codigo, Mensaje: f.Mensaje}
	n, _ := strconv.Atoi(f.Codigo)
	switch {
	case sunat.Transitorio(f.Codigo):
		s.fallaPasajera(emp, d, "SUNAT "+f.Codigo+": "+f.Mensaje)
	case n >= 2000 && n < 4000:
		d.Marcar(EstRechazado, "SUNAT "+f.Codigo+": "+f.Mensaje)
		s.publicar(eventos.Rechazado, emp, d)
	default:
		d.Marcar(EstError, "SUNAT "+f.Codigo+": "+f.Mensaje)
		s.publicar(eventos.Fallido, emp, d)
	}
}

func (s *Servicio) procesarCDR(emp *almacen.Empresa, d *almacen.Documento, cdr *sunat.CDR) {
	sinXML := *cdr
	sinXML.XML = nil
	d.CDR = &sinXML
	d.Error = nil
	detalle := "CDR " + cdr.Codigo + ": " + cdr.Descripcion
	switch cdr.Estado() {
	case "aceptado":
		d.Marcar(EstAceptado, detalle)
		s.publicar(eventos.Aceptado, emp, d)
	case "observado":
		d.Marcar(EstObservado, detalle+" · "+strings.Join(cdr.Notas, " | "))
		s.publicar(eventos.Observado, emp, d)
	case "rechazado":
		d.Error = &almacen.Error{Codigo: cdr.Codigo, Mensaje: cdr.Descripcion}
		d.Marcar(EstRechazado, detalle)
		s.publicar(eventos.Rechazado, emp, d)
	default:
		d.Error = &almacen.Error{Codigo: cdr.Codigo, Mensaje: cdr.Descripcion}
		d.Marcar(EstError, detalle)
		s.publicar(eventos.Fallido, emp, d)
	}
}

// ---------- Anular (síncrono, con nota de crédito) ----------

// Anular corrige una factura o boleta aceptada con una nota de crédito motivo 01 («anulación de la
// operación») por el total. Va por sendBill y SUNAT responde en el acto: no hay ticket ni cola.
// Si la nota sale aceptada, el comprobante original queda «anulado».
func (s *Servicio) Anular(ctx context.Context, emp *almacen.Empresa, id, motivo string) (*almacen.Documento, error) {
	orig, err := s.Alm.Documento(emp.RUC, id)
	if err != nil {
		return nil, err
	}
	c := orig.Comprobante
	if c == nil || (c.Tipo != modelo.Factura && c.Tipo != modelo.Boleta) {
		return nil, errors.New("solo se anulan facturas y boletas")
	}
	if orig.Estado != EstAceptado && orig.Estado != EstObservado {
		return nil, fmt.Errorf("solo se anula un comprobante aceptado por SUNAT (este está %s)", orig.Estado)
	}
	if strings.TrimSpace(motivo) == "" {
		motivo = "ANULACIÓN DE LA OPERACIÓN"
	}
	items := make([]modelo.Item, len(c.Items))
	for i, it := range c.Items {
		items[i] = modelo.Item{Codigo: it.Codigo, Descripcion: it.Descripcion, Unidad: it.Unidad,
			Cantidad: it.Cantidad, Precio: it.Precio, Afectacion: it.Afectacion}
	}
	nc := &modelo.Comprobante{Tipo: modelo.NotaCredito, Serie: c.Serie[:1] + "NC1", Moneda: c.Moneda,
		Cliente: c.Cliente, Items: items, DocAfectadoTipo: c.Tipo, DocAfectadoNumero: c.Numero(),
		CodMotivo: "01", DesMotivo: motivo}
	d, err := s.Emitir(ctx, emp, nc, true)
	if err != nil {
		return d, err
	}
	if d.Estado == EstAceptado || d.Estado == EstObservado {
		s.cambiarEstado(emp, orig.ID, EstAnulado, "anulado con la nota de crédito "+d.Numero, eventos.Anulado)
	}
	return d, nil
}

func (s *Servicio) cambiarEstado(emp *almacen.Empresa, id, estado, detalle, evento string) {
	d, err := s.Alm.Documento(emp.RUC, id)
	if err != nil {
		return
	}
	d.Marcar(estado, detalle)
	_ = s.Alm.GuardarDocumento(emp.RUC, d)
	if evento != "" {
		s.publicar(evento, emp, d)
	}
}

// Vigilar corre en segundo plano y reintenta los envíos que SUNAT no pudo atender, con espera
// creciente (30 s, 1 min, 2 min… hasta 10 min). Es lo que permite «disparar y olvidar» desde la tienda.
func (s *Servicio) Vigilar(ctx context.Context, cada time.Duration) {
	t := time.NewTicker(cada)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		emps, err := s.Alm.Empresas()
		if err != nil {
			continue
		}
		for _, emp := range emps {
			docs, _ := s.Alm.Documentos(emp.RUC)
			for _, d := range docs {
				if d.Clase == "comprobante" && d.Estado == EstPendEnvio && time.Since(d.Actualizado) > espera(d.Intentos) {
					if _, err := s.Enviar(ctx, emp, d.ID); err != nil {
						log.Printf("vigilante: %s: %v", d.Numero, err)
					}
				}
			}
		}
	}
}

func espera(intentos int) time.Duration {
	w := 30 * time.Second << max(0, intentos-1)
	return min(w, 10*time.Minute)
}

func ultimos[T any](xs []T, n int) []T {
	if len(xs) > n {
		return xs[len(xs)-n:]
	}
	return xs
}

// ---------- Eventos ----------

// Vista es lo que se publica de un documento (en eventos, webhooks y la API).
func Vista(d *almacen.Documento) map[string]any {
	v := map[string]any{
		"id": d.ID, "clase": d.Clase, "tipo": d.Tipo, "numero": d.Numero, "cliente": d.Cliente,
		"total": d.Total, "estado": d.Estado, "hash": d.Hash, "creado": d.Creado, "actualizado": d.Actualizado,
		"enlaces": map[string]string{
			"detalle": "/api/documentos/" + d.ID, "xml": "/api/documentos/" + d.ID + "/xml",
			"cdr": "/api/documentos/" + d.ID + "/cdr", "pdf": "/api/documentos/" + d.ID + "/pdf",
		},
	}
	if d.CDR != nil {
		v["cdr"] = map[string]any{"codigo": d.CDR.Codigo, "descripcion": d.CDR.Descripcion, "notas": d.CDR.Notas}
	}
	if d.Error != nil {
		v["error"] = d.Error
	}
	if n := len(d.Historial); n > 0 {
		v["ultimo_paso"] = d.Historial[n-1].Detalle
	}
	return v
}

func (s *Servicio) publicar(tipo string, emp *almacen.Empresa, d *almacen.Documento) {
	if s.Bus != nil {
		s.Bus.Publicar(eventos.Nuevo(tipo, emp.RUC, Vista(d)))
	}
}
