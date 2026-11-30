// Package api expone el servidor por HTTP/JSON. Cada empresa entra con su token (Authorization:
// Bearer fgo_…). Las rutas son delgadas: validan la entrada, llaman al servicio y responden.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"facturador/internal/almacen"
	"facturador/internal/eventos"
	"facturador/internal/modelo"
	"facturador/internal/pdf"
	"facturador/internal/servicio"
	"facturador/internal/webhook"
)

// API agrupa las dependencias de los manejadores.
type API struct {
	Svc         *servicio.Servicio
	Alm         *almacen.Almacen
	Bus         *eventos.Bus
	Despachador *webhook.Despachador
	TokenAdmin  string
	TokenDemo   string // si no está vacío, /api/demo lo entrega (solo para clases y pruebas locales)
	Web         fs.FS
	Inicio      time.Time

	muRecibidos sync.Mutex
	recibidos   []map[string]any

	muLimite sync.Mutex
	porIP    map[string][]time.Time
	delDia   map[string]int
}

type clave int

const claveEmpresa clave = 0

// Rutas arma el enrutador.
func (a *API) Rutas() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/salud", a.salud)
	m.HandleFunc("GET /api/demo", a.demo)
	m.HandleFunc("POST /api/empresas", a.crearEmpresa)

	priv := func(patron string, h http.HandlerFunc) { m.Handle(patron, a.auth(h)) }
	priv("GET /api/empresa", a.verEmpresa)
	priv("PUT /api/empresa", a.editarEmpresa)
	priv("GET /api/certificado", a.verCertificado)
	priv("POST /api/certificado", a.subirCertificado)
	priv("POST /api/certificado/prueba", a.certificadoPrueba)
	priv("POST /api/comprobantes", a.limitar(a.emitir))
	priv("GET /api/documentos", a.listar)
	priv("GET /api/documentos/{id}", a.detalle)
	priv("POST /api/documentos/{id}/enviar", a.enviar)
	priv("POST /api/documentos/{id}/anular", a.limitar(a.anular))
	priv("POST /api/demo/alterar", a.limitar(a.alterar))
	priv("GET /api/documentos/{id}/{archivo}", a.archivo)
	priv("GET /api/eventos", a.sse)
	priv("GET /api/webhooks", a.listarWebhooks)
	priv("POST /api/webhooks", a.crearWebhook)
	priv("DELETE /api/webhooks/{id}", a.borrarWebhook)
	priv("POST /api/webhooks/{id}/probar", a.probarWebhook)
	priv("GET /api/entregas", a.entregas)
	priv("GET /api/demo/recibidos", a.verRecibidos)
	m.HandleFunc("POST /demo/tienda/webhook", a.receptorDemo)
	if a.Web != nil {
		m.Handle("GET /", http.FileServerFS(a.Web))
	}
	return registro(cors(m))
}

// ---------- utilidades ----------

func responder(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func fallo(w http.ResponseWriter, status int, msg string, detalles ...string) {
	cuerpo := map[string]any{"error": msg}
	if len(detalles) > 0 {
		cuerpo["detalles"] = detalles
	}
	responder(w, status, cuerpo)
}

func leer(r *http.Request, v any) error {
	d := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("JSON inválido: %w", err)
	}
	return nil
}

func token(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	// EventSource y los enlaces a PDF no pueden mandar cabeceras: se acepta ?token=.
	return r.URL.Query().Get("token")
}

func (a *API) auth(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := token(r)
		if t == "" {
			fallo(w, http.StatusUnauthorized, "falta el token: Authorization: Bearer fgo_…")
			return
		}
		emp, err := a.Alm.EmpresaPorToken(t)
		if err != nil {
			fallo(w, http.StatusUnauthorized, "token inválido")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), claveEmpresa, emp)))
	})
}

func empresa(r *http.Request) *almacen.Empresa {
	return r.Context().Value(claveEmpresa).(*almacen.Empresa)
}

func cors(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

type grabadora struct {
	http.ResponseWriter
	status int
}

func (g *grabadora) WriteHeader(s int) { g.status = s; g.ResponseWriter.WriteHeader(s) }
func (g *grabadora) Flush() {
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func registro(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t0 := time.Now()
		g := &grabadora{ResponseWriter: w, status: 200}
		h.ServeHTTP(g, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/eventos" {
			log.Printf("%s %s → %d (%v)", r.Method, r.URL.Path, g.status, time.Since(t0).Round(time.Millisecond))
		}
	})
}

// ---------- empresa y certificado ----------

func (a *API) salud(w http.ResponseWriter, r *http.Request) {
	responder(w, 200, map[string]any{"ok": true, "servicio": "facturador-go", "desde": a.Inicio, "demo": a.TokenDemo != ""})
}

func (a *API) demo(w http.ResponseWriter, r *http.Request) {
	if a.TokenDemo == "" {
		fallo(w, 404, "el modo demostración está apagado")
		return
	}
	responder(w, 200, map[string]string{"token": a.TokenDemo})
}

type empresaEntrada struct {
	modelo.Empresa
	Ambiente   string `json:"ambiente"`
	UsuarioSOL string `json:"usuario_sol"`
	ClaveSOL   string `json:"clave_sol"`
}

func (a *API) crearEmpresa(w http.ResponseWriter, r *http.Request) {
	if a.TokenAdmin == "" || token(r) != a.TokenAdmin {
		fallo(w, 401, "crear empresas requiere el token de administrador")
		return
	}
	var in empresaEntrada
	if err := leer(r, &in); err != nil {
		fallo(w, 400, err.Error())
		return
	}
	emp, tok, err := a.Svc.CrearEmpresa(in.Empresa, in.Ambiente, in.UsuarioSOL, in.ClaveSOL)
	if err != nil {
		fallo(w, 422, err.Error())
		return
	}
	responder(w, 201, map[string]any{"empresa": publica(emp), "token": tok,
		"aviso": "guarda el token: no se vuelve a mostrar"})
}

func publica(e *almacen.Empresa) map[string]any {
	return map[string]any{"ruc": e.RUC, "razon_social": e.RazonSocial, "nombre_comercial": e.NombreComercial,
		"direccion": e.Direccion, "ambiente": e.Ambiente, "usuario_sol": e.UsuarioSOL,
		"certificado": e.Certificado, "series": e.Series}
}

func (a *API) verEmpresa(w http.ResponseWriter, r *http.Request) {
	responder(w, 200, publica(empresa(r)))
}

func (a *API) editarEmpresa(w http.ResponseWriter, r *http.Request) {
	emp := empresa(r)
	var in struct {
		RazonSocial     *string           `json:"razon_social"`
		NombreComercial *string           `json:"nombre_comercial"`
		Direccion       *modelo.Direccion `json:"direccion"`
		Ambiente        *string           `json:"ambiente"`
		UsuarioSOL      *string           `json:"usuario_sol"`
		ClaveSOL        *string           `json:"clave_sol"`
	}
	if err := leer(r, &in); err != nil {
		fallo(w, 400, err.Error())
		return
	}
	if in.RazonSocial != nil {
		emp.RazonSocial = *in.RazonSocial
	}
	if in.NombreComercial != nil {
		emp.NombreComercial = *in.NombreComercial
	}
	if in.Direccion != nil {
		emp.Direccion = *in.Direccion
	}
	if in.Ambiente != nil {
		if *in.Ambiente != "beta" && *in.Ambiente != "produccion" {
			fallo(w, 422, "ambiente: beta o produccion")
			return
		}
		emp.Ambiente = *in.Ambiente
	}
	if in.UsuarioSOL != nil {
		emp.UsuarioSOL = *in.UsuarioSOL
	}
	if in.ClaveSOL != nil {
		c, err := a.Alm.Cifrar([]byte(*in.ClaveSOL))
		if err != nil {
			fallo(w, 500, err.Error())
			return
		}
		emp.ClaveSOL = c
	}
	if err := a.Alm.GuardarEmpresa(emp); err != nil {
		fallo(w, 500, err.Error())
		return
	}
	responder(w, 200, publica(emp))
}

func (a *API) verCertificado(w http.ResponseWriter, r *http.Request) {
	emp := empresa(r)
	if emp.Certificado == nil {
		fallo(w, 404, "la empresa aún no tiene certificado")
		return
	}
	responder(w, 200, emp.Certificado)
}

// subirCertificado acepta multipart (campo «archivo» y «clave») o el archivo crudo con ?clave=.
func (a *API) subirCertificado(w http.ResponseWriter, r *http.Request) {
	var datos []byte
	clave := r.URL.Query().Get("clave")
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			fallo(w, 400, "formulario inválido: "+err.Error())
			return
		}
		f, _, err := r.FormFile("archivo")
		if err != nil {
			fallo(w, 400, "falta el campo «archivo» con el .pfx, .p12 o .pem")
			return
		}
		defer f.Close()
		datos, _ = io.ReadAll(io.LimitReader(f, 1<<20))
		clave = r.FormValue("clave")
	} else {
		datos, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
	}
	if len(datos) == 0 {
		fallo(w, 400, "el archivo está vacío")
		return
	}
	info, err := a.Svc.CambiarCertificado(empresa(r), datos, clave)
	if err != nil {
		fallo(w, 422, err.Error())
		return
	}
	responder(w, 200, info)
}

func (a *API) certificadoPrueba(w http.ResponseWriter, r *http.Request) {
	info, err := a.Svc.UsarCertificadoPrueba(empresa(r))
	if err != nil {
		fallo(w, 422, err.Error())
		return
	}
	responder(w, 200, info)
}

// ---------- documentos ----------

func (a *API) emitir(w http.ResponseWriter, r *http.Request) {
	var c modelo.Comprobante
	if err := leer(r, &c); err != nil {
		fallo(w, 400, err.Error())
		return
	}
	enviar := r.URL.Query().Get("enviar") != "false"
	d, err := a.Svc.Emitir(r.Context(), empresa(r), &c, enviar)
	var ev *servicio.ErrValidacion
	switch {
	case errors.As(err, &ev):
		fallo(w, 422, "el comprobante no pasó la validación", ev.Problemas...)
	case errors.Is(err, servicio.ErrDuplicado):
		fallo(w, 409, err.Error())
	case err != nil && d == nil:
		fallo(w, 500, err.Error())
	default:
		status := 201
		if d.Estado == servicio.EstRechazado || d.Estado == servicio.EstError {
			status = 200 // se registró, pero SUNAT no lo aceptó: el estado lo dice
		}
		responder(w, status, a.vistaCompleta(d))
	}
}

func (a *API) vistaCompleta(d *almacen.Documento) map[string]any {
	v := servicio.Vista(d)
	v["historial"] = d.Historial
	v["intercambios"] = d.Intercambios
	v["intentos"] = d.Intentos
	v["creado"] = d.Creado
	if d.Comprobante != nil {
		v["comprobante"] = d.Comprobante // lo usa el asistente de nota de crédito del visor
	}
	if d.Comprobante != nil {
		v["comprobante"] = d.Comprobante
	}
	return v
}

func (a *API) listar(w http.ResponseWriter, r *http.Request) {
	docs, err := a.Alm.Documentos(empresa(r).RUC)
	if err != nil {
		fallo(w, 500, err.Error())
		return
	}
	clase, estado := r.URL.Query().Get("clase"), r.URL.Query().Get("estado")
	out := []map[string]any{}
	for _, d := range docs {
		if (clase == "" || d.Clase == clase) && (estado == "" || d.Estado == estado) {
			out = append(out, servicio.Vista(d))
		}
	}
	responder(w, 200, out)
}

func (a *API) detalle(w http.ResponseWriter, r *http.Request) {
	d, err := a.Alm.Documento(empresa(r).RUC, r.PathValue("id"))
	if err != nil {
		fallo(w, 404, "no existe ese documento")
		return
	}
	responder(w, 200, a.vistaCompleta(d))
}

func (a *API) enviar(w http.ResponseWriter, r *http.Request) {
	d, err := a.Svc.Enviar(r.Context(), empresa(r), r.PathValue("id"))
	if d == nil {
		fallo(w, 404, "no existe ese documento")
		return
	}
	if err != nil {
		fallo(w, 409, err.Error())
		return
	}
	responder(w, 200, a.vistaCompleta(d))
}

// anular emite una nota de crédito motivo 01 por el total y, si SUNAT la acepta, marca el original
// como anulado. Es síncrono: no usa la cola de SUNAT.
func (a *API) anular(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Motivo string `json:"motivo"`
	}
	if r.ContentLength != 0 {
		if err := leer(r, &in); err != nil {
			fallo(w, 400, err.Error())
			return
		}
	}
	d, err := a.Svc.Anular(r.Context(), empresa(r), r.PathValue("id"), in.Motivo)
	var ev *servicio.ErrValidacion
	switch {
	case errors.Is(err, almacen.ErrNoExiste):
		fallo(w, 404, "no existe ese documento")
	case errors.As(err, &ev):
		fallo(w, 422, "la nota de crédito no pasó la validación", ev.Problemas...)
	case err != nil && d == nil:
		fallo(w, 409, err.Error())
	default:
		responder(w, 201, a.vistaCompleta(d))
	}
}

// archivo sirve xml, zip, cdr (XML de la constancia), cdr.zip y pdf.
func (a *API) archivo(w http.ResponseWriter, r *http.Request) {
	emp, id := empresa(r), r.PathValue("id")
	d, err := a.Alm.Documento(emp.RUC, id)
	if err != nil {
		fallo(w, 404, "no existe ese documento")
		return
	}
	var nombre, tipo string
	switch r.PathValue("archivo") {
	case "xml":
		nombre, tipo = id+".xml", "application/xml"
	case "zip":
		nombre, tipo = id+".zip", "application/zip"
	case "cdr":
		nombre, tipo = "R-"+id+".xml", "application/xml"
	case "cdr.zip":
		nombre, tipo = "R-"+id+".zip", "application/zip"
	case "pdf":
		b, err := pdf.Generar(emp, d, r.URL.Query().Get("formato"))
		if err != nil {
			fallo(w, 422, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		disp := "inline"
		if r.URL.Query().Get("descargar") != "" {
			disp = "attachment"
		}
		w.Header().Set("Content-Disposition", disp+`; filename="`+id+`.pdf"`)
		_, _ = w.Write(b)
		return
	case "qr.png":
		if d.Comprobante == nil {
			fallo(w, 404, "sin QR")
			return
		}
		b, err := pdf.QRPNG(emp.RUC, d.Comprobante, 360)
		if err != nil {
			fallo(w, 500, err.Error())
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		_, _ = w.Write(b)
		return
	default:
		fallo(w, 404, "archivos: xml, zip, cdr, cdr.zip, pdf, qr.png")
		return
	}
	b, err := a.Alm.Archivo(emp.RUC, id, nombre)
	if err != nil {
		fallo(w, 404, "todavía no existe "+nombre)
		return
	}
	w.Header().Set("Content-Type", tipo)
	if r.URL.Query().Get("descargar") != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+nombre+`"`)
	}
	_, _ = w.Write(b)
}

// sse es el emisor de status en vivo: un flujo text/event-stream con cada cambio de la empresa.
func (a *API) sse(w http.ResponseWriter, r *http.Request) {
	emp := empresa(r)
	fl, ok := w.(http.Flusher)
	if !ok {
		fallo(w, 500, "el servidor no admite flujos")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, baja := a.Bus.Suscribir()
	defer baja()
	fmt.Fprintf(w, "event: hola\ndata: {\"ruc\":%q}\n\n", emp.RUC)
	fl.Flush()
	latido := time.NewTicker(20 * time.Second)
	defer latido.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-latido.C:
			fmt.Fprint(w, ": latido\n\n")
			fl.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.RUC != emp.RUC {
				continue
			}
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", ev.ID, ev.Tipo, b)
			fl.Flush()
		}
	}
}

// ---------- webhooks ----------

func (a *API) listarWebhooks(w http.ResponseWriter, r *http.Request) {
	ws, err := a.Alm.Webhooks(empresa(r).RUC)
	if err != nil {
		fallo(w, 500, err.Error())
		return
	}
	out := []map[string]any{}
	for _, x := range ws {
		out = append(out, map[string]any{"id": x.ID, "url": x.URL, "eventos": x.Eventos, "activo": x.Activo, "creado": x.Creado})
	}
	responder(w, 200, out)
}

func (a *API) crearWebhook(w http.ResponseWriter, r *http.Request) {
	emp := empresa(r)
	var in struct {
		URL     string   `json:"url"`
		Eventos []string `json:"eventos"`
	}
	if err := leer(r, &in); err != nil {
		fallo(w, 400, err.Error())
		return
	}
	if !strings.HasPrefix(in.URL, "http://") && !strings.HasPrefix(in.URL, "https://") {
		fallo(w, 422, "la URL debe empezar con http:// o https://")
		return
	}
	if len(in.Eventos) == 0 {
		in.Eventos = []string{"*"}
	}
	wh, secreto, err := a.NuevoWebhook(emp.RUC, in.URL, in.Eventos)
	if err != nil {
		fallo(w, 500, err.Error())
		return
	}
	responder(w, 201, map[string]any{"id": wh.ID, "url": wh.URL, "eventos": wh.Eventos, "secreto": secreto,
		"aviso": "guarda el secreto: con él verificas la cabecera X-Facturador-Firma. No se vuelve a mostrar."})
}

// NuevoWebhook registra una suscripción y devuelve el secreto en claro (una sola vez).
func (a *API) NuevoWebhook(ruc, url string, evs []string) (almacen.Webhook, string, error) {
	secreto := almacen.NuevoToken("whsec_")
	cif, err := a.Alm.Cifrar([]byte(secreto))
	if err != nil {
		return almacen.Webhook{}, "", err
	}
	ws, err := a.Alm.Webhooks(ruc)
	if err != nil {
		return almacen.Webhook{}, "", err
	}
	wh := almacen.Webhook{ID: almacen.NuevoID("wh_"), URL: url, Eventos: evs, Secreto: cif, Activo: true, Creado: time.Now()}
	return wh, secreto, a.Alm.GuardarWebhooks(ruc, append(ws, wh))
}

func (a *API) borrarWebhook(w http.ResponseWriter, r *http.Request) {
	emp := empresa(r)
	ws, err := a.Alm.Webhooks(emp.RUC)
	if err != nil {
		fallo(w, 500, err.Error())
		return
	}
	var quedan []almacen.Webhook
	for _, x := range ws {
		if x.ID != r.PathValue("id") {
			quedan = append(quedan, x)
		}
	}
	if len(quedan) == len(ws) {
		fallo(w, 404, "no existe ese webhook")
		return
	}
	if err := a.Alm.GuardarWebhooks(emp.RUC, quedan); err != nil {
		fallo(w, 500, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) probarWebhook(w http.ResponseWriter, r *http.Request) {
	emp := empresa(r)
	ws, _ := a.Alm.Webhooks(emp.RUC)
	for _, x := range ws {
		if x.ID == r.PathValue("id") {
			ev := eventos.Nuevo(eventos.Prueba, emp.RUC, map[string]any{"mensaje": "hola desde facturador-go"})
			responder(w, 200, a.Despachador.Entregar(r.Context(), ev, x))
			return
		}
	}
	fallo(w, 404, "no existe ese webhook")
}

func (a *API) entregas(w http.ResponseWriter, r *http.Request) {
	es, err := a.Alm.Entregas(empresa(r).RUC, 50)
	if err != nil {
		fallo(w, 500, err.Error())
		return
	}
	if es == nil {
		es = []almacen.Entrega{}
	}
	responder(w, 200, es)
}

// receptorDemo hace de «la tienda»: recibe el webhook, verifica la firma y lo guarda en memoria.
// Así se ve en clase el recorrido completo sin montar otra aplicación.
func (a *API) receptorDemo(w http.ResponseWriter, r *http.Request) {
	cuerpo, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var ev eventos.Evento
	_ = json.Unmarshal(cuerpo, &ev)
	valida := false
	if ws, err := a.Alm.Webhooks(ev.RUC); err == nil {
		for _, x := range ws {
			if x.ID == r.Header.Get(webhook.CabWebhook) {
				if s, err := a.Alm.Descifrar(x.Secreto); err == nil {
					valida = webhook.Verificar(string(s), r.Header.Get(webhook.CabFecha), r.Header.Get(webhook.CabFirma), cuerpo)
				}
			}
		}
	}
	a.muRecibidos.Lock()
	a.recibidos = append([]map[string]any{{"recibido": time.Now(), "firma_valida": valida, "evento": ev.Tipo,
		"entrega": r.Header.Get(webhook.CabEntrega), "datos": ev.Datos, "ruc": ev.RUC}}, a.recibidos...)
	if len(a.recibidos) > 40 {
		a.recibidos = a.recibidos[:40]
	}
	a.muRecibidos.Unlock()
	if !valida {
		fallo(w, 401, "firma inválida: la tienda descarta el aviso")
		return
	}
	responder(w, 200, map[string]bool{"ok": true})
}

func (a *API) verRecibidos(w http.ResponseWriter, r *http.Request) {
	ruc := empresa(r).RUC
	a.muRecibidos.Lock()
	defer a.muRecibidos.Unlock()
	out := []map[string]any{}
	for _, x := range a.recibidos {
		if x["ruc"] == ruc {
			out = append(out, x)
		}
	}
	responder(w, 200, out)
}

// alterar es el experimento de clase: firma una boleta, le cambia una letra y la manda a SUNAT beta.
func (a *API) alterar(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Descripcion string `json:"descripcion"`
	}
	if r.ContentLength != 0 {
		if err := leer(r, &in); err != nil {
			fallo(w, 400, err.Error())
			return
		}
	}
	res, err := a.Svc.DemoAlterar(r.Context(), empresa(r), in.Descripcion)
	if err != nil {
		fallo(w, 422, err.Error())
		return
	}
	responder(w, 200, res)
}

// Límites para cuando el servidor está expuesto (en clase): 12 envíos por minuto por IP y 600 por día
// por empresa. Lo que pasa de ahí se responde 429, sin llegar a SUNAT.
const (
	limitePorMinuto = 12
	limitePorDia    = 600
)

func ipCliente(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip // detrás de nginx
	}
	if i := strings.LastIndexByte(r.RemoteAddr, ':'); i > 0 {
		return r.RemoteAddr[:i]
	}
	return r.RemoteAddr
}

func (a *API) limitar(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip, ahora := ipCliente(r), time.Now()
		dia := empresa(r).RUC + "|" + ahora.Format("2006-01-02")
		a.muLimite.Lock()
		if a.porIP == nil {
			a.porIP, a.delDia = map[string][]time.Time{}, map[string]int{}
		}
		recientes := a.porIP[ip][:0]
		for _, t := range a.porIP[ip] {
			if ahora.Sub(t) < time.Minute {
				recientes = append(recientes, t)
			}
		}
		pasa := len(recientes) < limitePorMinuto && a.delDia[dia] < limitePorDia
		if pasa {
			recientes = append(recientes, ahora)
			a.delDia[dia]++
		}
		a.porIP[ip] = recientes
		a.muLimite.Unlock()
		if !pasa {
			fallo(w, http.StatusTooManyRequests, "demasiados envíos seguidos: espera un minuto")
			return
		}
		h(w, r)
	}
}
