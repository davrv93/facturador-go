// Package modelo define los comprobantes (factura, boleta, nota de crédito, resumen diario y baja),
// calcula sus importes y los valida antes de convertirlos en XML. Es la parte que no sabe nada de
// SUNAT ni de HTTP: solo reglas de negocio.
package modelo

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// Tipos de comprobante (catálogo 01 de SUNAT).
const (
	Factura     = "01"
	Boleta      = "03"
	NotaCredito = "07"
)

// Tipos de documento de identidad (catálogo 06).
const (
	DocSinDoc = "0"
	DocDNI    = "1"
	DocCE     = "4"
	DocRUC    = "6"
	DocPasap  = "7"
)

// TasaIGV es el IGV vigente (18 %: 16 % IGV + 2 % IPM).
const TasaIGV = 0.18

// Lima es la hora oficial de los comprobantes.
var Lima = time.FixedZone("America/Lima", -5*3600)

// Direccion del emisor.
type Direccion struct {
	Ubigeo       string `json:"ubigeo"`
	Departamento string `json:"departamento"`
	Provincia    string `json:"provincia"`
	Distrito     string `json:"distrito"`
	Urbanizacion string `json:"urbanizacion,omitempty"`
	Direccion    string `json:"direccion"`
	CodLocal     string `json:"cod_local"`
	CodigoPais   string `json:"codigo_pais"`
}

// Empresa es el emisor.
type Empresa struct {
	RUC             string    `json:"ruc"`
	RazonSocial     string    `json:"razon_social"`
	NombreComercial string    `json:"nombre_comercial,omitempty"`
	Direccion       Direccion `json:"direccion"`
	Email           string    `json:"email,omitempty"`
	Telefono        string    `json:"telefono,omitempty"`
}

// Cliente es el adquiriente.
type Cliente struct {
	TipoDoc     string `json:"tipo_doc"`
	NumDoc      string `json:"num_doc"`
	RazonSocial string `json:"razon_social"`
	Direccion   string `json:"direccion,omitempty"`
	Email       string `json:"email,omitempty"`
}

// Item es una línea del comprobante. La tienda manda el precio con IGV (el que ve el cliente);
// el servidor calcula el valor sin IGV, la base y el impuesto.
type Item struct {
	Codigo      string  `json:"codigo,omitempty"`
	Descripcion string  `json:"descripcion"`
	Unidad      string  `json:"unidad,omitempty"` // NIU = unidad (bienes), ZZ = servicio
	Cantidad    float64 `json:"cantidad"`
	Precio      float64 `json:"precio"`               // precio unitario con IGV
	Afectacion  string  `json:"afectacion,omitempty"` // 10 gravado, 20 exonerado, 30 inafecto (catálogo 07)

	// Calculados
	ValorUnitario  float64 `json:"valor_unitario"`
	ValorVenta     float64 `json:"valor_venta"`
	BaseIGV        float64 `json:"base_igv"`
	PorcentajeIGV  float64 `json:"porcentaje_igv"`
	IGV            float64 `json:"igv"`
	TotalImpuestos float64 `json:"total_impuestos"`
	Total          float64 `json:"total"`
}

// Comprobante es una factura (01), boleta (03) o nota de crédito (07).
type Comprobante struct {
	Tipo          string    `json:"tipo"`
	Serie         string    `json:"serie"`
	Correlativo   int       `json:"correlativo"`
	FechaEmision  time.Time `json:"fecha_emision"`
	Moneda        string    `json:"moneda"`
	TipoOperacion string    `json:"tipo_operacion"`
	Cliente       Cliente   `json:"cliente"`
	Items         []Item    `json:"items"`
	Observacion   string    `json:"observacion,omitempty"`

	// Solo nota de crédito: qué comprobante corrige y por qué (catálogo 09).
	DocAfectadoTipo   string `json:"doc_afectado_tipo,omitempty"`
	DocAfectadoNumero string `json:"doc_afectado_numero,omitempty"`
	CodMotivo         string `json:"cod_motivo,omitempty"`
	DesMotivo         string `json:"des_motivo,omitempty"`

	// Calculados
	OpGravadas     float64 `json:"op_gravadas"`
	OpExoneradas   float64 `json:"op_exoneradas"`
	OpInafectas    float64 `json:"op_inafectas"`
	IGV            float64 `json:"igv"`
	TotalImpuestos float64 `json:"total_impuestos"`
	ValorVenta     float64 `json:"valor_venta"`
	SubTotal       float64 `json:"sub_total"`
	Total          float64 `json:"total"`
	Leyenda        string  `json:"leyenda"`
}

// Numero devuelve SERIE-CORRELATIVO, como lo pide SUNAT (F001-25).
func (c *Comprobante) Numero() string { return fmt.Sprintf("%s-%d", c.Serie, c.Correlativo) }

// Nombre es el nombre del archivo para SUNAT: RUC-TIPO-SERIE-CORRELATIVO.
func (c *Comprobante) Nombre(ruc string) string {
	return fmt.Sprintf("%s-%s-%s-%d", ruc, c.Tipo, c.Serie, c.Correlativo)
}

// NombreTipo es el nombre legible del tipo.
func NombreTipo(tipo string) string {
	switch tipo {
	case Factura:
		return "FACTURA ELECTRÓNICA"
	case Boleta:
		return "BOLETA DE VENTA ELECTRÓNICA"
	case NotaCredito:
		return "NOTA DE CRÉDITO ELECTRÓNICA"
	}
	return "COMPROBANTE"
}

// R2 redondea a 2 decimales (céntimos).
func R2(x float64) float64 { return math.Round(x*100+copysign(1e-9, x)) / 100 }

func copysign(a, b float64) float64 { return math.Copysign(a, b) }

// Completar pone los valores por defecto y calcula los importes.
func (c *Comprobante) Completar() {
	if c.Moneda == "" {
		c.Moneda = "PEN"
	}
	if c.TipoOperacion == "" {
		c.TipoOperacion = "0101" // venta interna
	}
	if c.FechaEmision.IsZero() {
		c.FechaEmision = time.Now().In(Lima).Truncate(time.Second)
	} else {
		c.FechaEmision = c.FechaEmision.In(Lima)
	}
	if c.Cliente.TipoDoc == DocSinDoc && c.Cliente.NumDoc == "" {
		c.Cliente.NumDoc = "-"
	}
	c.OpGravadas, c.OpExoneradas, c.OpInafectas, c.IGV = 0, 0, 0, 0
	for i := range c.Items {
		it := &c.Items[i]
		if it.Unidad == "" {
			it.Unidad = "NIU"
		}
		if it.Afectacion == "" {
			it.Afectacion = "10"
		}
		it.Total = R2(it.Cantidad * it.Precio)
		if it.Afectacion == "10" {
			it.ValorVenta = R2(it.Total / (1 + TasaIGV))
			it.IGV = R2(it.Total - it.ValorVenta)
			it.PorcentajeIGV = TasaIGV * 100
			c.OpGravadas += it.ValorVenta
		} else {
			it.ValorVenta = it.Total
			it.IGV = 0
			it.PorcentajeIGV = 0
			if it.Afectacion == "20" {
				c.OpExoneradas += it.ValorVenta
			} else {
				c.OpInafectas += it.ValorVenta
			}
		}
		it.BaseIGV = it.ValorVenta
		it.TotalImpuestos = it.IGV
		if it.Cantidad != 0 {
			it.ValorUnitario = it.ValorVenta / it.Cantidad
		}
		c.IGV += it.IGV
	}
	c.OpGravadas, c.OpExoneradas, c.OpInafectas, c.IGV = R2(c.OpGravadas), R2(c.OpExoneradas), R2(c.OpInafectas), R2(c.IGV)
	c.TotalImpuestos = c.IGV
	c.ValorVenta = R2(c.OpGravadas + c.OpExoneradas + c.OpInafectas)
	c.SubTotal = R2(c.ValorVenta + c.IGV)
	c.Total = c.SubTotal
	c.Leyenda = MontoEnLetras(c.Total, c.Moneda)
}

var (
	reSerieF = regexp.MustCompile(`^F[A-Z0-9]{3}$`)
	reSerieB = regexp.MustCompile(`^B[A-Z0-9]{3}$`)
	reRUC    = regexp.MustCompile(`^(10|15|16|17|20)\d{9}$`)
	reDNI    = regexp.MustCompile(`^\d{8}$`)
)

// Validar revisa lo que SUNAT rechazaría. Devuelve la lista de problemas (vacía = válido).
// Validar aquí es más barato que esperar el rechazo: no gasta un número ni una llamada.
func (c *Comprobante) Validar() []string {
	var e []string
	switch c.Tipo {
	case Factura:
		if !reSerieF.MatchString(c.Serie) {
			e = append(e, "la serie de una factura empieza con F y tiene 4 caracteres (F001)")
		}
		if c.Cliente.TipoDoc != DocRUC {
			e = append(e, "la factura exige que el cliente tenga RUC (tipo_doc 6)")
		}
	case Boleta:
		if !reSerieB.MatchString(c.Serie) {
			e = append(e, "la serie de una boleta empieza con B y tiene 4 caracteres (B001)")
		}
	case NotaCredito:
		if !reSerieF.MatchString(c.Serie) && !reSerieB.MatchString(c.Serie) {
			e = append(e, "la serie de la nota empieza con F (si corrige una factura) o B (si corrige una boleta)")
		}
		if c.DocAfectadoNumero == "" || c.DocAfectadoTipo == "" {
			e = append(e, "la nota de crédito necesita el comprobante que corrige (doc_afectado_tipo y doc_afectado_numero)")
		} else if c.Serie[:1] != c.DocAfectadoNumero[:1] {
			e = append(e, "la serie de la nota debe empezar con la misma letra que la del comprobante que corrige")
		}
		if c.CodMotivo == "" || c.DesMotivo == "" {
			e = append(e, "la nota de crédito necesita cod_motivo (catálogo 09, p. ej. 01 anulación) y des_motivo")
		}
	default:
		e = append(e, "tipo de comprobante no soportado: usa 01 (factura), 03 (boleta) o 07 (nota de crédito)")
	}
	if c.Correlativo < 1 || c.Correlativo > 99999999 {
		e = append(e, "el correlativo va de 1 a 99999999")
	}
	switch c.Cliente.TipoDoc {
	case DocRUC:
		if !reRUC.MatchString(c.Cliente.NumDoc) {
			e = append(e, "el RUC del cliente tiene 11 dígitos y empieza con 10, 15, 16, 17 o 20")
		}
	case DocDNI:
		if !reDNI.MatchString(c.Cliente.NumDoc) {
			e = append(e, "el DNI del cliente tiene 8 dígitos")
		}
	case DocSinDoc, DocCE, DocPasap:
	default:
		e = append(e, "tipo_doc del cliente: 6 RUC, 1 DNI, 4 carné de extranjería, 7 pasaporte o 0 sin documento")
	}
	if strings.TrimSpace(c.Cliente.RazonSocial) == "" {
		e = append(e, "falta el nombre o la razón social del cliente")
	}
	if len(c.Items) == 0 {
		e = append(e, "el comprobante necesita al menos un ítem")
	}
	for i, it := range c.Items {
		if strings.TrimSpace(it.Descripcion) == "" {
			e = append(e, fmt.Sprintf("ítem %d: falta la descripción", i+1))
		}
		if it.Cantidad <= 0 {
			e = append(e, fmt.Sprintf("ítem %d: la cantidad debe ser mayor que cero", i+1))
		}
		if it.Precio <= 0 {
			e = append(e, fmt.Sprintf("ítem %d: el precio debe ser mayor que cero", i+1))
		}
		switch it.Afectacion {
		case "", "10", "20", "30":
		default:
			e = append(e, fmt.Sprintf("ítem %d: afectación %q no soportada (10 gravado, 20 exonerado, 30 inafecto)", i+1, it.Afectacion))
		}
	}
	if c.Tipo == Boleta && c.Total > 700 && c.Cliente.TipoDoc == DocSinDoc {
		e = append(e, "una boleta de más de S/ 700 exige identificar al cliente (DNI o RUC)")
	}
	if c.FechaEmision.After(time.Now().Add(10 * time.Minute)) {
		e = append(e, "la fecha de emisión no puede estar en el futuro")
	}
	return e
}

// LineaResumen es una boleta (o nota) dentro de un resumen diario.
type LineaResumen struct {
	Tipo         string  `json:"tipo"`
	Numero       string  `json:"numero"` // B001-25
	ClienteTipo  string  `json:"cliente_tipo"`
	ClienteNum   string  `json:"cliente_num"`
	Estado       string  `json:"estado"` // 1 adicionar, 2 modificar, 3 anular
	Total        float64 `json:"total"`
	OpGravadas   float64 `json:"op_gravadas"`
	OpExoneradas float64 `json:"op_exoneradas"`
	OpInafectas  float64 `json:"op_inafectas"`
	IGV          float64 `json:"igv"`
}

// Resumen es el resumen diario de boletas (RC). Se envía de forma asíncrona: SUNAT devuelve un ticket.
type Resumen struct {
	Correlativo     int            `json:"correlativo"`
	FechaGeneracion time.Time      `json:"fecha_generacion"` // día de las boletas
	FechaResumen    time.Time      `json:"fecha_resumen"`    // día del envío
	Moneda          string         `json:"moneda"`
	Lineas          []LineaResumen `json:"lineas"`
}

// ID es RC-AAAAMMDD-N.
func (r *Resumen) ID() string {
	return fmt.Sprintf("RC-%s-%d", r.FechaResumen.In(Lima).Format("20060102"), r.Correlativo)
}

// LineaBaja es un comprobante que se da de baja.
type LineaBaja struct {
	Tipo        string `json:"tipo"`
	Serie       string `json:"serie"`
	Correlativo int    `json:"correlativo"`
	Motivo      string `json:"motivo"`
}

// Baja es la comunicación de baja (RA) de facturas. También devuelve ticket.
type Baja struct {
	Correlativo       int         `json:"correlativo"`
	FechaGeneracion   time.Time   `json:"fecha_generacion"`
	FechaComunicacion time.Time   `json:"fecha_comunicacion"`
	Lineas            []LineaBaja `json:"lineas"`
}

// ID es RA-AAAAMMDD-N.
func (b *Baja) ID() string {
	return fmt.Sprintf("RA-%s-%d", b.FechaComunicacion.In(Lima).Format("20060102"), b.Correlativo)
}
