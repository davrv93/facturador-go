// Package pdf genera la representación impresa: lo que ve y guarda el cliente. No es el comprobante
// (ese es el XML firmado); es su «foto», con el QR y el código hash que permiten verificarlo.
// Formatos: A4 y ticket de 80 mm.
package pdf

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/go-pdf/fpdf"
	qrcode "github.com/skip2/go-qrcode"

	"facturador/internal/almacen"
	"facturador/internal/modelo"
)

// QR arma el contenido del QR que pide SUNAT:
// RUC|TIPO|SERIE|NÚMERO|IGV|TOTAL|FECHA|TIPO DOC CLIENTE|NÚM DOC CLIENTE|
func QR(ruc string, c *modelo.Comprobante) string {
	return strings.Join([]string{ruc, c.Tipo, c.Serie, fmt.Sprint(c.Correlativo), fmt.Sprintf("%.2f", c.IGV),
		fmt.Sprintf("%.2f", c.Total), c.FechaEmision.In(modelo.Lima).Format("2006-01-02"),
		c.Cliente.TipoDoc, c.Cliente.NumDoc}, "|") + "|"
}

// QRPNG devuelve el QR del comprobante como imagen PNG (para mostrarlo en una página).
func QRPNG(ruc string, c *modelo.Comprobante, tam int) ([]byte, error) {
	return qrcode.Encode(QR(ruc, c), qrcode.Medium, tam)
}

var nombreDoc = map[string]string{"0": "DOC", "1": "DNI", "4": "C.E.", "6": "RUC", "7": "PASAPORTE"}

// Generar devuelve el PDF de un comprobante. formato: "a4" o "ticket".
func Generar(emp *almacen.Empresa, d *almacen.Documento, formato string) ([]byte, error) {
	c := d.Comprobante
	if c == nil {
		return nil, fmt.Errorf("%s no es un comprobante con representación impresa", d.Numero)
	}
	png, err := qrcode.Encode(QR(emp.RUC, c), qrcode.Medium, 320)
	if err != nil {
		return nil, err
	}
	if formato == "ticket" {
		return ticket(emp, d, c, png)
	}
	return a4(emp, d, c, png)
}

func mon(c *modelo.Comprobante) string {
	if c.Moneda == "USD" {
		return "US$"
	}
	return "S/"
}

func pie(emp *almacen.Empresa, d *almacen.Documento) (estado string) {
	switch {
	case d.Estado == "anulado":
		// el último paso dice con qué nota de crédito se anuló
		estado = "ANULADO: " + d.Historial[len(d.Historial)-1].Detalle
	case d.CDR != nil:
		estado = "SUNAT: " + d.CDR.Descripcion
	default:
		estado = "SUNAT: aún no enviado (" + d.Estado + ")"
	}
	return
}

func a4(emp *almacen.Empresa, d *almacen.Documento, c *modelo.Comprobante, png []byte) ([]byte, error) {
	p := fpdf.New("P", "mm", "A4", "")
	tr := p.UnicodeTranslatorFromDescriptor("")
	p.SetMargins(14, 14, 14)
	p.SetAutoPageBreak(true, 18)
	p.AddPage()
	if emp.Ambiente == "beta" {
		marcaDeAgua(p, tr)
	}

	// Emisor
	p.SetTextColor(22, 24, 29)
	p.SetFont("Helvetica", "B", 17)
	nombre := emp.NombreComercial
	if nombre == "" {
		nombre = emp.RazonSocial
	}
	p.SetXY(14, 16)
	p.MultiCell(110, 7, tr(nombre), "", "L", false)
	p.SetFont("Helvetica", "", 9)
	p.SetTextColor(74, 79, 90)
	p.SetX(14)
	p.MultiCell(110, 4.6, tr(emp.RazonSocial+"\n"+emp.Direccion.Direccion+" - "+emp.Direccion.Distrito+" - "+
		emp.Direccion.Provincia+" - "+emp.Direccion.Departamento), "", "L", false)

	// Recuadro del documento
	p.SetDrawColor(154, 79, 8)
	p.SetLineWidth(0.6)
	p.Rect(130, 14, 66, 32, "D")
	p.SetTextColor(22, 24, 29)
	p.SetFont("Helvetica", "B", 11)
	p.SetXY(130, 17)
	p.CellFormat(66, 6, "R.U.C. "+emp.RUC, "", 2, "C", false, 0, "")
	p.SetFillColor(154, 79, 8)
	p.SetTextColor(255, 255, 255)
	p.SetFont("Helvetica", "B", 9.5)
	p.CellFormat(66, 8, tr(modelo.NombreTipo(c.Tipo)), "", 2, "C", true, 0, "")
	p.SetTextColor(22, 24, 29)
	p.SetFont("Helvetica", "B", 13)
	p.CellFormat(66, 9, c.Numero(), "", 2, "C", false, 0, "")

	// Cliente
	p.SetY(52)
	p.SetFont("Helvetica", "", 9)
	fila := func(etq, val string) {
		p.SetFont("Helvetica", "B", 9)
		p.CellFormat(34, 5.5, tr(etq), "", 0, "L", false, 0, "")
		p.SetFont("Helvetica", "", 9)
		p.CellFormat(0, 5.5, tr(val), "", 1, "L", false, 0, "")
	}
	fila("Señor(es):", c.Cliente.RazonSocial)
	fila(nombreDoc[c.Cliente.TipoDoc]+":", c.Cliente.NumDoc)
	fila("Fecha de emisión:", c.FechaEmision.In(modelo.Lima).Format("02/01/2006 15:04"))
	fila("Moneda:", map[string]string{"PEN": "SOLES", "USD": "DÓLARES AMERICANOS"}[c.Moneda])
	if c.Tipo == modelo.NotaCredito {
		fila("Documento que modifica:", c.DocAfectadoNumero)
		fila("Motivo:", c.CodMotivo+" - "+c.DesMotivo)
	} else if c.Tipo == modelo.Factura {
		fila("Forma de pago:", "Contado")
	}

	// Ítems
	p.Ln(4)
	p.SetFillColor(234, 229, 218)
	p.SetFont("Helvetica", "B", 8.5)
	anchos := []float64{16, 16, 92, 29, 29}
	for i, h := range []string{"CANT.", "UNIDAD", "DESCRIPCIÓN", "P. UNIT.", "IMPORTE"} {
		al := "C"
		if i >= 3 {
			al = "R"
		}
		p.CellFormat(anchos[i], 7, tr(h), "", 0, al, true, 0, "")
	}
	p.Ln(-1)
	p.SetFont("Helvetica", "", 9)
	p.SetDrawColor(222, 215, 200)
	p.SetLineWidth(0.2)
	for _, it := range c.Items {
		desc := it.Descripcion
		if it.Codigo != "" {
			desc = it.Codigo + " · " + desc
		}
		p.CellFormat(anchos[0], 6.5, fmt.Sprint(it.Cantidad), "B", 0, "C", false, 0, "")
		p.CellFormat(anchos[1], 6.5, it.Unidad, "B", 0, "C", false, 0, "")
		p.CellFormat(anchos[2], 6.5, tr(recortar(desc, 60)), "B", 0, "L", false, 0, "")
		p.CellFormat(anchos[3], 6.5, fmt.Sprintf("%.2f", it.Precio), "B", 0, "R", false, 0, "")
		p.CellFormat(anchos[4], 6.5, fmt.Sprintf("%.2f", it.Total), "B", 1, "R", false, 0, "")
	}

	// Totales
	p.Ln(3)
	y := p.GetY()
	tot := func(etq string, v float64, fuerte bool) {
		p.SetX(124)
		estilo := ""
		if fuerte {
			estilo = "B"
		}
		p.SetFont("Helvetica", estilo, 9.5)
		p.CellFormat(42, 6, tr(etq), "", 0, "R", false, 0, "")
		p.CellFormat(30, 6, fmt.Sprintf("%s %.2f", mon(c), v), "", 1, "R", false, 0, "")
	}
	if c.OpGravadas > 0 {
		tot("Op. gravada", c.OpGravadas, false)
	}
	if c.OpExoneradas > 0 {
		tot("Op. exonerada", c.OpExoneradas, false)
	}
	if c.OpInafectas > 0 {
		tot("Op. inafecta", c.OpInafectas, false)
	}
	tot("IGV 18 %", c.IGV, false)
	tot("IMPORTE TOTAL", c.Total, true)
	p.SetXY(14, y)
	p.SetFont("Helvetica", "B", 8.5)
	p.MultiCell(105, 4.6, tr(c.Leyenda), "", "L", false)

	// QR, hash y estado
	if p.GetY() < y+34 {
		p.SetY(y + 34)
	}
	p.Ln(4)
	yq := p.GetY()
	p.RegisterImageOptionsReader("qr", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(png))
	p.ImageOptions("qr", 14, yq, 30, 30, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
	p.SetXY(48, yq+1)
	p.SetFont("Helvetica", "", 8.5)
	p.SetTextColor(74, 79, 90)
	p.MultiCell(148, 4.6, tr("Representación impresa de la "+strings.ToLower(modelo.NombreTipo(c.Tipo))+
		".\nCódigo hash: "+d.Hash+"\n"+pie(emp, d)+"\nEmitido con facturador-go · ambiente "+emp.Ambiente), "", "L", false)
	return salida(p)
}

func ticket(emp *almacen.Empresa, d *almacen.Documento, c *modelo.Comprobante, png []byte) ([]byte, error) {
	alto := 150.0 + 9*float64(len(c.Items))
	p := fpdf.NewCustom(&fpdf.InitType{UnitStr: "mm", Size: fpdf.SizeType{Wd: 80, Ht: alto}})
	tr := p.UnicodeTranslatorFromDescriptor("")
	p.SetMargins(5, 5, 5)
	p.SetAutoPageBreak(false, 0)
	p.AddPage()
	w := 70.0
	centro := func(estilo string, tam float64, txt string) {
		p.SetFont("Helvetica", estilo, tam)
		p.MultiCell(w, tam*0.45, tr(txt), "", "C", false)
	}
	nombre := emp.NombreComercial
	if nombre == "" {
		nombre = emp.RazonSocial
	}
	centro("B", 11, nombre)
	centro("", 7.5, emp.RazonSocial+"\nRUC "+emp.RUC+"\n"+emp.Direccion.Direccion)
	p.Ln(2)
	centro("B", 9, modelo.NombreTipo(c.Tipo)+"\n"+c.Numero())
	if emp.Ambiente == "beta" {
		centro("B", 7.5, "PRUEBA · SIN VALOR TRIBUTARIO")
	}
	p.Ln(2)
	p.SetFont("Helvetica", "", 7.5)
	p.MultiCell(w, 3.6, tr("Fecha: "+c.FechaEmision.In(modelo.Lima).Format("02/01/2006 15:04")+
		"\nCliente: "+c.Cliente.RazonSocial+"\n"+nombreDoc[c.Cliente.TipoDoc]+": "+c.Cliente.NumDoc), "", "L", false)
	linea := func() { y := p.GetY() + 1; p.Line(5, y, 75, y); p.SetY(y + 1.5) }
	linea()
	for _, it := range c.Items {
		p.SetFont("Helvetica", "", 7.5)
		p.MultiCell(w, 3.6, tr(recortar(it.Descripcion, 48)), "", "L", false)
		p.CellFormat(45, 3.8, fmt.Sprintf("%v x %.2f", it.Cantidad, it.Precio), "", 0, "L", false, 0, "")
		p.CellFormat(25, 3.8, fmt.Sprintf("%.2f", it.Total), "", 1, "R", false, 0, "")
	}
	linea()
	tot := func(etq string, v float64, fuerte bool) {
		est := ""
		if fuerte {
			est = "B"
		}
		p.SetFont("Helvetica", est, 8)
		p.CellFormat(45, 4.2, tr(etq), "", 0, "R", false, 0, "")
		p.CellFormat(25, 4.2, fmt.Sprintf("%s %.2f", mon(c), v), "", 1, "R", false, 0, "")
	}
	if c.OpGravadas > 0 {
		tot("Op. gravada", c.OpGravadas, false)
	}
	tot("IGV 18 %", c.IGV, false)
	tot("TOTAL", c.Total, true)
	p.Ln(1)
	p.SetFont("Helvetica", "", 6.8)
	p.MultiCell(w, 3.2, tr(c.Leyenda), "", "L", false)
	p.Ln(1)
	p.RegisterImageOptionsReader("qr", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(png))
	p.ImageOptions("qr", 25, p.GetY(), 30, 30, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
	p.SetY(p.GetY() + 31)
	p.SetFont("Helvetica", "", 6.5)
	p.MultiCell(w, 3, tr("Hash: "+d.Hash+"\n"+pie(emp, d)+"\nRepresentación impresa · facturador-go"), "", "C", false)
	return salida(p)
}

func marcaDeAgua(p *fpdf.Fpdf, tr func(string) string) {
	p.SetFont("Helvetica", "B", 40)
	p.SetTextColor(238, 226, 210)
	p.TransformBegin()
	p.TransformRotate(35, 105, 160)
	p.Text(28, 170, tr("PRUEBA · SIN VALOR"))
	p.TransformEnd()
	p.SetTextColor(22, 24, 29)
}

func recortar(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func salida(p *fpdf.Fpdf) ([]byte, error) {
	var b bytes.Buffer
	if err := p.Output(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
