package servicio

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"time"

	"facturador/internal/almacen"
	"facturador/internal/firma"
	"facturador/internal/modelo"
	"facturador/internal/ubl"
)

// Alteracion es el resultado del experimento «cambia una letra».
type Alteracion struct {
	Original     string `json:"original"`
	Alterado     string `json:"alterado"`
	HashOriginal string `json:"hash_original"`
	HashAlterado string `json:"hash_alterado"`
	Codigo       string `json:"codigo"`
	Mensaje      string `json:"mensaje"`
	Aceptado     bool   `json:"aceptado"`
	Milisegundos int64  `json:"ms"`
	Comprobante  string `json:"comprobante"`
}

var reFirma = regexp.MustCompile(`(?s)<ds:Signature .*?</ds:Signature>`)

// huella recalcula el DigestValue de un XML firmado por este servidor: como el XML ya está en forma
// canónica, basta quitar la declaración y la firma (la transformación «enveloped») y aplicar SHA-1.
func huella(doc []byte) string {
	if i := bytes.IndexByte(doc, '\n'); i >= 0 {
		doc = doc[i+1:]
	}
	s := sha1.Sum(reFirma.ReplaceAll(doc, nil))
	return base64.StdEncoding.EncodeToString(s[:])
}

// cambiarLetra cambia la última letra de la primera palabra: «Arroz» → «Arros».
func cambiarLetra(palabra string) string {
	r := []rune(palabra)
	if len(r) == 0 {
		return "x"
	}
	if r[len(r)-1] == 's' {
		r[len(r)-1] = 'z'
	} else {
		r[len(r)-1] = 's'
	}
	return string(r)
}

// DemoAlterar firma una boleta de una sola línea, le cambia una letra a la descripción DESPUÉS de firmar
// y la envía a SUNAT. SUNAT debe rechazarla con el error 2335 («alterado»). Solo en beta, no se guarda.
func (s *Servicio) DemoAlterar(ctx context.Context, emp *almacen.Empresa, descripcion string) (*Alteracion, error) {
	if emp.Ambiente != "beta" {
		return nil, errors.New("el experimento solo se hace en el ambiente beta")
	}
	descripcion = strings.TrimSpace(descripcion)
	if descripcion == "" || len(descripcion) > 120 {
		descripcion = "Arroz Costeño extra 5 kg"
	}
	cert, err := s.certificado(emp.RUC)
	if err != nil {
		return nil, err
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(9_000_000))
	c := &modelo.Comprobante{Tipo: modelo.Boleta, Serie: "BALT", Correlativo: int(n.Int64()) + 1,
		Cliente: modelo.Cliente{TipoDoc: modelo.DocSinDoc, RazonSocial: "CLIENTE DE PRUEBA"},
		Items:   []modelo.Item{{Descripcion: descripcion, Cantidad: 1, Precio: 10}}}
	c.Completar()
	r, err := firma.Firmar(ubl.Factura(emp.Empresa, c), cert, ubl.IDFirma)
	if err != nil {
		return nil, err
	}
	original := strings.Fields(descripcion)[0]
	alterado := cambiarLetra(original)
	marca := []byte("<cbc:Description>" + xmlEsc(original))
	xml := bytes.Replace(r.XML, marca, []byte("<cbc:Description>"+xmlEsc(alterado)), 1)
	out := &Alteracion{Original: original, Alterado: alterado, HashOriginal: r.Hash, HashAlterado: huella(xml), Comprobante: c.Numero()}
	cli, err := s.cliente(emp)
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	res, err := cli.EnviarComprobante(ctx, c.Nombre(emp.RUC), xml)
	out.Milisegundos = time.Since(t0).Milliseconds()
	switch {
	case err != nil:
		return nil, errors.New("SUNAT no respondió: " + err.Error())
	case res.Fault != nil:
		out.Codigo, out.Mensaje = res.Fault.Codigo, res.Fault.Mensaje
	default:
		out.Codigo, out.Mensaje, out.Aceptado = res.CDR.Codigo, res.CDR.Descripcion, res.CDR.Estado() == "aceptado"
	}
	return out, nil
}

func xmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
