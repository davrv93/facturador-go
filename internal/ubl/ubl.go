// Package ubl convierte el modelo en XML UBL 2.1 con las reglas de SUNAT. Es un port de las plantillas
// de Greenter (invoice2.1, notacr2.1, summary y voided), limitado a lo que usa una tienda: operaciones
// gravadas, exoneradas e inafectas, pago al contado y moneda PEN o USD.
//
// En UBL el ORDEN de los elementos es parte del esquema: si cambias el orden, SUNAT rechaza el XML
// aunque estén todos los datos.
package ubl

import (
	"strconv"
	"strings"

	"facturador/internal/modelo"
	"facturador/internal/xmlc"
)

// Espacios de nombres.
const (
	NsInvoice    = "urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"
	NsCreditNote = "urn:oasis:names:specification:ubl:schema:xsd:CreditNote-2"
	NsSummary    = "urn:sunat:names:specification:ubl:peru:schema:xsd:SummaryDocuments-1"
	NsVoided     = "urn:sunat:names:specification:ubl:peru:schema:xsd:VoidedDocuments-1"
	NsCAC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2"
	NsCBC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"
	NsDS         = "http://www.w3.org/2000/09/xmldsig#"
	NsEXT        = "urn:oasis:names:specification:ubl:schema:xsd:CommonExtensionComponents-2"
	NsSAC        = "urn:sunat:names:specification:ubl:peru:schema:xsd:SunatAggregateComponents-1"
)

// IDFirma une la firma (ds:Signature) con su referencia en cac:Signature.
const IDFirma = "FACTURADOR-GO-SIGN"

type e = xmlc.Nodo

var E, T = xmlc.E, xmlc.T

// n2 escribe un importe con 2 decimales: 118.00.
func n2(x float64) string { return strconv.FormatFloat(modelo.R2(x), 'f', 2, 64) }

// nl escribe hasta 10 decimales sin ceros sobrantes (mínimo 2): valores unitarios como 3.3898305085.
func nl(x float64) string {
	s := strconv.FormatFloat(x, 'f', 10, 64)
	s = strings.TrimRight(s, "0")
	if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i-1 < 2 {
		s += strings.Repeat("0", 2-(len(s)-i-1))
	}
	return s
}

// num escribe una cantidad sin decimales sobrantes: 2, 1.5.
func num(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

func raiz(nombre, nsPorDefecto string, sac bool) *e {
	r := E(nombre).DeclararNS("", nsPorDefecto).DeclararNS("cac", NsCAC).DeclararNS("cbc", NsCBC).
		DeclararNS("ds", NsDS).DeclararNS("ext", NsEXT)
	if sac {
		r.DeclararNS("sac", NsSAC)
	}
	// La firma va dentro de este ExtensionContent vacío.
	return r.Con(E("ext:UBLExtensions", E("ext:UBLExtension", E("ext:ExtensionContent"))))
}

func firmaUBL(emp modelo.Empresa) *e {
	return E("cac:Signature",
		T("cbc:ID", "SIGN"+emp.RUC),
		E("cac:SignatoryParty",
			E("cac:PartyIdentification", T("cbc:ID", emp.RUC)),
			E("cac:PartyName", T("cbc:Name", emp.RazonSocial))),
		E("cac:DigitalSignatureAttachment",
			E("cac:ExternalReference", T("cbc:URI", "#"+IDFirma))))
}

func proveedor(emp modelo.Empresa) *e {
	d := emp.Direccion
	return E("cac:AccountingSupplierParty", E("cac:Party",
		E("cac:PartyIdentification", T("cbc:ID", emp.RUC, "schemeID", "6")),
		xmlc.Si(emp.NombreComercial != "", func() *e { return E("cac:PartyName", T("cbc:Name", emp.NombreComercial)) }),
		E("cac:PartyLegalEntity",
			T("cbc:RegistrationName", emp.RazonSocial),
			E("cac:RegistrationAddress",
				T("cbc:ID", d.Ubigeo),
				T("cbc:AddressTypeCode", d.CodLocal),
				xmlc.Si(d.Urbanizacion != "", func() *e { return T("cbc:CitySubdivisionName", d.Urbanizacion) }),
				T("cbc:CityName", d.Provincia),
				T("cbc:CountrySubentity", d.Departamento),
				T("cbc:District", d.Distrito),
				E("cac:AddressLine", T("cbc:Line", d.Direccion)),
				E("cac:Country", T("cbc:IdentificationCode", d.CodigoPais)))),
		xmlc.Si(emp.Email != "" || emp.Telefono != "", func() *e {
			return E("cac:Contact",
				xmlc.Si(emp.Telefono != "", func() *e { return T("cbc:Telephone", emp.Telefono) }),
				xmlc.Si(emp.Email != "", func() *e { return T("cbc:ElectronicMail", emp.Email) }))
		})))
}

func cliente(c modelo.Cliente) *e {
	return E("cac:AccountingCustomerParty", E("cac:Party",
		E("cac:PartyIdentification", T("cbc:ID", c.NumDoc, "schemeID", c.TipoDoc)),
		E("cac:PartyLegalEntity",
			T("cbc:RegistrationName", c.RazonSocial),
			xmlc.Si(c.Direccion != "", func() *e {
				return E("cac:RegistrationAddress",
					E("cac:AddressLine", T("cbc:Line", c.Direccion)),
					E("cac:Country", T("cbc:IdentificationCode", "PE")))
			})),
		xmlc.Si(c.Email != "", func() *e { return E("cac:Contact", T("cbc:ElectronicMail", c.Email)) })))
}

// tributo devuelve el esquema del catálogo 05 según la afectación del catálogo 07.
func tributo(afectacion string) (id, nombre, codigo string) {
	switch afectacion {
	case "10":
		return "1000", "IGV", "VAT"
	case "20":
		return "9997", "EXO", "VAT"
	case "30":
		return "9998", "INA", "FRE"
	}
	return "9996", "GRA", "FRE"
}

func subtotal(moneda string, base, monto float64, id, nombre, codigo string) *e {
	return E("cac:TaxSubtotal",
		T("cbc:TaxableAmount", n2(base), "currencyID", moneda),
		T("cbc:TaxAmount", n2(monto), "currencyID", moneda),
		E("cac:TaxCategory", E("cac:TaxScheme", T("cbc:ID", id), T("cbc:Name", nombre), T("cbc:TaxTypeCode", codigo))))
}

func impuestos(c *modelo.Comprobante) *e {
	m := c.Moneda
	hayOtros := c.OpExoneradas > 0 || c.OpInafectas > 0
	return E("cac:TaxTotal",
		T("cbc:TaxAmount", n2(c.TotalImpuestos), "currencyID", m),
		xmlc.Si(c.OpGravadas > 0 || !hayOtros, func() *e { return subtotal(m, c.OpGravadas, c.IGV, "1000", "IGV", "VAT") }),
		xmlc.Si(c.OpExoneradas > 0, func() *e { return subtotal(m, c.OpExoneradas, 0, "9997", "EXO", "VAT") }),
		xmlc.Si(c.OpInafectas > 0, func() *e { return subtotal(m, c.OpInafectas, 0, "9998", "INA", "FRE") }))
}

func linea(etiqueta, etiquetaCantidad string, i int, it modelo.Item, m string) *e {
	id, nombre, codigo := tributo(it.Afectacion)
	return E(etiqueta,
		T("cbc:ID", strconv.Itoa(i+1)),
		T(etiquetaCantidad, num(it.Cantidad), "unitCode", it.Unidad),
		T("cbc:LineExtensionAmount", n2(it.ValorVenta), "currencyID", m),
		E("cac:PricingReference", E("cac:AlternativeConditionPrice",
			T("cbc:PriceAmount", nl(it.Precio), "currencyID", m),
			T("cbc:PriceTypeCode", "01"))),
		E("cac:TaxTotal",
			T("cbc:TaxAmount", n2(it.TotalImpuestos), "currencyID", m),
			E("cac:TaxSubtotal",
				T("cbc:TaxableAmount", n2(it.BaseIGV), "currencyID", m),
				T("cbc:TaxAmount", n2(it.IGV), "currencyID", m),
				E("cac:TaxCategory",
					T("cbc:Percent", num(it.PorcentajeIGV)),
					T("cbc:TaxExemptionReasonCode", it.Afectacion),
					E("cac:TaxScheme", T("cbc:ID", id), T("cbc:Name", nombre), T("cbc:TaxTypeCode", codigo))))),
		E("cac:Item",
			T("cbc:Description", it.Descripcion),
			xmlc.Si(it.Codigo != "", func() *e { return E("cac:SellersItemIdentification", T("cbc:ID", it.Codigo)) })),
		E("cac:Price", T("cbc:PriceAmount", nl(it.ValorUnitario), "currencyID", m)))
}

func cabecera(c *modelo.Comprobante) []*e {
	f := c.FechaEmision.In(modelo.Lima)
	return []*e{
		T("cbc:UBLVersionID", "2.1"),
		T("cbc:CustomizationID", "2.0"),
		T("cbc:ID", c.Numero()),
		T("cbc:IssueDate", f.Format("2006-01-02")),
		T("cbc:IssueTime", f.Format("15:04:05")),
	}
}

// Factura arma una factura (01) o una boleta (03): ambas son un <Invoice>.
func Factura(emp modelo.Empresa, c *modelo.Comprobante) *e {
	m := c.Moneda
	r := raiz("Invoice", NsInvoice, false).Con(cabecera(c)...).Con(
		T("cbc:InvoiceTypeCode", c.Tipo, "listID", c.TipoOperacion),
		T("cbc:Note", c.Leyenda, "languageLocaleID", "1000"),
		xmlc.Si(c.Observacion != "", func() *e { return T("cbc:Note", c.Observacion) }),
		T("cbc:DocumentCurrencyCode", m),
		firmaUBL(emp),
		proveedor(emp),
		cliente(c.Cliente),
		// Desde 2021 la factura debe decir si es al contado o al crédito.
		xmlc.Si(c.Tipo == modelo.Factura, func() *e {
			return E("cac:PaymentTerms", T("cbc:ID", "FormaPago"), T("cbc:PaymentMeansID", "Contado"))
		}),
		impuestos(c),
		E("cac:LegalMonetaryTotal",
			T("cbc:LineExtensionAmount", n2(c.ValorVenta), "currencyID", m),
			T("cbc:TaxInclusiveAmount", n2(c.SubTotal), "currencyID", m),
			T("cbc:PayableAmount", n2(c.Total), "currencyID", m)),
	)
	for i, it := range c.Items {
		r.Con(linea("cac:InvoiceLine", "cbc:InvoicedQuantity", i, it, m))
	}
	return r
}

// NotaCredito arma una nota de crédito (07) que corrige una factura o boleta.
func NotaCredito(emp modelo.Empresa, c *modelo.Comprobante) *e {
	m := c.Moneda
	r := raiz("CreditNote", NsCreditNote, false).Con(cabecera(c)...).Con(
		T("cbc:Note", c.Leyenda, "languageLocaleID", "1000"),
		T("cbc:DocumentCurrencyCode", m),
		E("cac:DiscrepancyResponse",
			T("cbc:ReferenceID", c.DocAfectadoNumero),
			T("cbc:ResponseCode", c.CodMotivo),
			T("cbc:Description", c.DesMotivo)),
		E("cac:BillingReference", E("cac:InvoiceDocumentReference",
			T("cbc:ID", c.DocAfectadoNumero),
			T("cbc:DocumentTypeCode", c.DocAfectadoTipo))),
		firmaUBL(emp),
		proveedor(emp),
		cliente(c.Cliente),
		impuestos(c),
		E("cac:LegalMonetaryTotal", T("cbc:PayableAmount", n2(c.Total), "currencyID", m)),
	)
	for i, it := range c.Items {
		r.Con(linea("cac:CreditNoteLine", "cbc:CreditedQuantity", i, it, m))
	}
	return r
}

func proveedorResumen(emp modelo.Empresa) *e {
	return E("cac:AccountingSupplierParty",
		T("cbc:CustomerAssignedAccountID", emp.RUC),
		T("cbc:AdditionalAccountID", "6"),
		E("cac:Party", E("cac:PartyLegalEntity", T("cbc:RegistrationName", emp.RazonSocial))))
}

// Resumen arma el resumen diario de boletas (RC).
// El servidor NO lo usa: va por la cola asíncrona de SUNAT (sendSummary + ticket), y el 16-11-2026 beta
// respondía 0135 «No se pudo encolar el pedido» a todos, también a Greenter. Las boletas se envían
// una por una y se anula con nota de crédito. Queda aquí como parte del port de Greenter.
func Resumen(emp modelo.Empresa, r *modelo.Resumen) *e {
	m := r.Moneda
	if m == "" {
		m = "PEN"
	}
	x := raiz("SummaryDocuments", NsSummary, true).Con(
		T("cbc:UBLVersionID", "2.0"),
		T("cbc:CustomizationID", "1.1"),
		T("cbc:ID", r.ID()),
		T("cbc:ReferenceDate", r.FechaGeneracion.In(modelo.Lima).Format("2006-01-02")),
		T("cbc:IssueDate", r.FechaResumen.In(modelo.Lima).Format("2006-01-02")),
		firmaUBL(emp),
		proveedorResumen(emp),
	)
	for i, l := range r.Lineas {
		pago := func(monto float64, instr string) *e {
			return xmlc.Si(monto > 0, func() *e {
				return E("sac:BillingPayment", T("cbc:PaidAmount", n2(monto), "currencyID", m), T("cbc:InstructionID", instr))
			})
		}
		x.Con(E("sac:SummaryDocumentsLine",
			T("cbc:LineID", strconv.Itoa(i+1)),
			T("cbc:DocumentTypeCode", l.Tipo),
			T("cbc:ID", l.Numero),
			E("cac:AccountingCustomerParty",
				T("cbc:CustomerAssignedAccountID", l.ClienteNum),
				T("cbc:AdditionalAccountID", l.ClienteTipo)),
			E("cac:Status", T("cbc:ConditionCode", l.Estado)),
			T("sac:TotalAmount", n2(l.Total), "currencyID", m),
			pago(l.OpGravadas, "01"),
			pago(l.OpExoneradas, "02"),
			pago(l.OpInafectas, "03"),
			E("cac:TaxTotal",
				T("cbc:TaxAmount", n2(l.IGV), "currencyID", m),
				E("cac:TaxSubtotal",
					T("cbc:TaxAmount", n2(l.IGV), "currencyID", m),
					// La tasa es obligatoria en el resumen (sin ella: error 2992).
					E("cac:TaxCategory", T("cbc:Percent", n2(modelo.TasaIGV*100)),
						E("cac:TaxScheme", T("cbc:ID", "1000"), T("cbc:Name", "IGV"), T("cbc:TaxTypeCode", "VAT"))))),
		))
	}
	return x
}

// Baja arma la comunicación de baja (RA).
// El servidor NO lo usa: va por la cola asíncrona de SUNAT (sendSummary + ticket), y el 16-11-2026 beta
// respondía 0135 «No se pudo encolar el pedido» a todos, también a Greenter. Las boletas se envían
// una por una y se anula con nota de crédito. Queda aquí como parte del port de Greenter.
func Baja(emp modelo.Empresa, b *modelo.Baja) *e {
	x := raiz("VoidedDocuments", NsVoided, true).Con(
		T("cbc:UBLVersionID", "2.0"),
		T("cbc:CustomizationID", "1.0"),
		T("cbc:ID", b.ID()),
		T("cbc:ReferenceDate", b.FechaGeneracion.In(modelo.Lima).Format("2006-01-02")),
		T("cbc:IssueDate", b.FechaComunicacion.In(modelo.Lima).Format("2006-01-02")),
		firmaUBL(emp),
		proveedorResumen(emp),
	)
	for i, l := range b.Lineas {
		x.Con(E("sac:VoidedDocumentsLine",
			T("cbc:LineID", strconv.Itoa(i+1)),
			T("cbc:DocumentTypeCode", l.Tipo),
			T("sac:DocumentSerialID", l.Serie),
			T("sac:DocumentNumberID", strconv.Itoa(l.Correlativo)),
			T("sac:VoidReasonDescription", l.Motivo)))
	}
	return x
}
