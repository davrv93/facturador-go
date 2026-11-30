// Package firma firma comprobantes con XMLDSig «enveloped», igual que Greenter y como lo valida SUNAT:
//
//  1. Resumen (DigestValue): SHA-1 de la forma canónica C14N del documento SIN la firma.
//  2. SignedInfo: dice qué se resumió y con qué algoritmos. Se canonicaliza con los espacios de nombres
//     que hereda de la raíz (C14N inclusiva) y eso es lo que se firma con la llave RSA (SignatureValue).
//  3. La firma completa, con el certificado (X509Certificate), se mete en ext:ExtensionContent.
//
// SUNAT hace lo inverso: quita la firma, recalcula el resumen y verifica la firma con el certificado.
// Si alguien cambia un solo carácter del XML, el resumen ya no coincide: error 2335 («alterado»).
package firma

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"strings"

	"facturador/internal/certificado"
	"facturador/internal/xmlc"
)

// Algoritmos (los mismos que usa Greenter por defecto).
const (
	AlgC14N      = "http://www.w3.org/TR/2001/REC-xml-c14n-20010315"
	AlgRSASHA1   = "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
	AlgEnveloped = "http://www.w3.org/2000/09/xmldsig#enveloped-signature"
	AlgSHA1      = "http://www.w3.org/2000/09/xmldsig#sha1"
)

// Resultado es el XML firmado y los datos que van en la representación impresa.
type Resultado struct {
	XML            []byte // el archivo listo para comprimir y enviar
	Hash           string // DigestValue: el «código hash» que se imprime en el PDF
	SignatureValue string
}

// Firmar firma el documento armado con xmlc. idFirma es el Id de ds:Signature (cac:Signature lo cita).
func Firmar(raiz *xmlc.Nodo, cert *certificado.Certificado, idFirma string) (*Resultado, error) {
	ext := raiz.Buscar("ext:ExtensionContent")
	if ext == nil {
		return nil, errors.New("el documento no tiene ext:ExtensionContent para la firma")
	}
	ext.Quitar() // por si se vuelve a firmar

	// 1. Resumen del documento canónico sin firma.
	sum := sha1.Sum(raiz.Bytes())
	digest := base64.StdEncoding.EncodeToString(sum[:])

	// 2. SignedInfo: el contenido es el mismo dentro y fuera del documento; al firmarlo se le
	// agregan los xmlns heredados de la raíz, porque así lo ve un verificador C14N inclusivo.
	interior := `<ds:CanonicalizationMethod Algorithm="` + AlgC14N + `"></ds:CanonicalizationMethod>` +
		`<ds:SignatureMethod Algorithm="` + AlgRSASHA1 + `"></ds:SignatureMethod>` +
		`<ds:Reference URI=""><ds:Transforms><ds:Transform Algorithm="` + AlgEnveloped + `"></ds:Transform></ds:Transforms>` +
		`<ds:DigestMethod Algorithm="` + AlgSHA1 + `"></ds:DigestMethod><ds:DigestValue>` + digest + `</ds:DigestValue></ds:Reference>`
	canonico := `<ds:SignedInfo` + xmlc.DeclaracionesNS(raiz.NS()) + `>` + interior + `</ds:SignedInfo>`
	h := sha1.Sum([]byte(canonico))
	sig, err := rsa.SignPKCS1v15(rand.Reader, cert.Llave, crypto.SHA1, h[:])
	if err != nil {
		return nil, err
	}
	valor := base64.StdEncoding.EncodeToString(sig)

	// 3. La firma completa dentro de ExtensionContent.
	var b strings.Builder
	b.WriteString(`<ds:Signature Id="` + xmlc.EscAttr(idFirma) + `"><ds:SignedInfo>` + interior + `</ds:SignedInfo>`)
	b.WriteString(`<ds:SignatureValue>` + valor + `</ds:SignatureValue>`)
	b.WriteString(`<ds:KeyInfo><ds:X509Data><ds:X509Certificate>` + base64.StdEncoding.EncodeToString(cert.Cert.Raw) +
		`</ds:X509Certificate></ds:X509Data></ds:KeyInfo></ds:Signature>`)
	ext.Con(xmlc.Crudo([]byte(b.String())))

	return &Resultado{XML: raiz.Documento(), Hash: digest, SignatureValue: valor}, nil
}

// Verificar comprueba la firma de un documento firmado por este servidor (mismo nodo): recalcula el
// resumen sin la firma y verifica SignatureValue con la llave pública del certificado.
func Verificar(raiz *xmlc.Nodo, r *Resultado, cert *certificado.Certificado) error {
	ext := raiz.Buscar("ext:ExtensionContent")
	firmado := raiz.Bytes()
	ext.Quitar()
	defer ext.Con(xmlc.Crudo(extraerFirma(firmado)))
	sum := sha1.Sum(raiz.Bytes())
	if base64.StdEncoding.EncodeToString(sum[:]) != r.Hash {
		return errors.New("el resumen no coincide: el documento cambió después de firmarse")
	}
	interior := `<ds:CanonicalizationMethod Algorithm="` + AlgC14N + `"></ds:CanonicalizationMethod>` +
		`<ds:SignatureMethod Algorithm="` + AlgRSASHA1 + `"></ds:SignatureMethod>` +
		`<ds:Reference URI=""><ds:Transforms><ds:Transform Algorithm="` + AlgEnveloped + `"></ds:Transform></ds:Transforms>` +
		`<ds:DigestMethod Algorithm="` + AlgSHA1 + `"></ds:DigestMethod><ds:DigestValue>` + r.Hash + `</ds:DigestValue></ds:Reference>`
	h := sha1.Sum([]byte(`<ds:SignedInfo` + xmlc.DeclaracionesNS(raiz.NS()) + `>` + interior + `</ds:SignedInfo>`))
	sig, err := base64.StdEncoding.DecodeString(r.SignatureValue)
	if err != nil {
		return err
	}
	return rsa.VerifyPKCS1v15(&cert.Llave.PublicKey, crypto.SHA1, h[:], sig)
}

func extraerFirma(doc []byte) []byte {
	s := string(doc)
	i, j := strings.Index(s, "<ds:Signature "), strings.Index(s, "</ds:Signature>")
	if i < 0 || j < 0 {
		return nil
	}
	return []byte(s[i : j+len("</ds:Signature>")])
}
