// Package certificado acepta el certificado digital del emisor (.pfx/.p12 con clave, o .pem con la
// llave) y lo valida: que la llave corresponda al certificado, que sea RSA y que esté vigente.
// Trae integrado el certificado de PRUEBA para el ambiente beta de SUNAT (usuario MODDATOS).
package certificado

import (
	"bytes"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	pkcs12 "software.sslmate.com/src/go-pkcs12"
)

//go:embed prueba.pem
var pemPrueba []byte

// Certificado es el par certificado + llave privada con el que se firman los comprobantes.
type Certificado struct {
	Cert   *x509.Certificate
	Llave  *rsa.PrivateKey
	Cadena []*x509.Certificate
}

// Info es lo que se puede mostrar del certificado (nunca la llave).
type Info struct {
	Sujeto        string    `json:"sujeto"`
	Emisor        string    `json:"emisor"`
	RUC           string    `json:"ruc,omitempty"`
	Serie         string    `json:"serie"`
	HuellaSHA256  string    `json:"huella_sha256"`
	Desde         time.Time `json:"desde"`
	Hasta         time.Time `json:"hasta"`
	DiasRestantes int       `json:"dias_restantes"`
	Vigente       bool      `json:"vigente"`
	Autofirmado   bool      `json:"autofirmado"`
	BitsLlave     int       `json:"bits_llave"`
	DePrueba      bool      `json:"de_prueba"`
}

// Prueba devuelve el certificado de prueba integrado (solo sirve en el ambiente beta).
func Prueba() (*Certificado, error) { return DesdePEM(pemPrueba) }

// Cargar detecta el formato por el contenido: PEM si trae «-----BEGIN», PFX/P12 en otro caso.
func Cargar(datos []byte, clave string) (*Certificado, error) {
	if bytes.Contains(datos, []byte("-----BEGIN")) {
		return DesdePEM(datos)
	}
	return DesdePFX(datos, clave)
}

// DesdePFX abre un .pfx/.p12 con su clave.
func DesdePFX(datos []byte, clave string) (*Certificado, error) {
	llave, cert, cadena, err := pkcs12.DecodeChain(datos, clave)
	if err != nil {
		if errors.Is(err, pkcs12.ErrIncorrectPassword) {
			return nil, errors.New("la clave del certificado no es correcta")
		}
		return nil, fmt.Errorf("no se pudo leer el .pfx: %w", err)
	}
	rsaKey, ok := llave.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("la llave del certificado no es RSA: SUNAT solo acepta RSA")
	}
	return validar(&Certificado{Cert: cert, Llave: rsaKey, Cadena: cadena})
}

// DesdePEM lee un PEM con el certificado y la llave privada (PKCS#8 o PKCS#1).
func DesdePEM(datos []byte) (*Certificado, error) {
	c := &Certificado{}
	for {
		var b *pem.Block
		b, datos = pem.Decode(datos)
		if b == nil {
			break
		}
		switch b.Type {
		case "CERTIFICATE":
			x, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("certificado ilegible: %w", err)
			}
			if c.Cert == nil {
				c.Cert = x
			} else {
				c.Cadena = append(c.Cadena, x)
			}
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("llave ilegible: %w", err)
			}
			rk, ok := k.(*rsa.PrivateKey)
			if !ok {
				return nil, errors.New("la llave no es RSA: SUNAT solo acepta RSA")
			}
			c.Llave = rk
		case "RSA PRIVATE KEY":
			k, err := x509.ParsePKCS1PrivateKey(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("llave ilegible: %w", err)
			}
			c.Llave = k
		case "ENCRYPTED PRIVATE KEY":
			return nil, errors.New("la llave del PEM está cifrada: súbelo como .pfx con su clave")
		}
	}
	if c.Cert == nil {
		return nil, errors.New("el archivo no trae el certificado (BEGIN CERTIFICATE)")
	}
	if c.Llave == nil {
		return nil, errors.New("el archivo no trae la llave privada (BEGIN PRIVATE KEY)")
	}
	return validar(c)
}

func validar(c *Certificado) (*Certificado, error) {
	pub, ok := c.Cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("el certificado no es RSA: SUNAT solo acepta RSA")
	}
	if pub.N.Cmp(c.Llave.N) != 0 || pub.E != c.Llave.E {
		return nil, errors.New("la llave privada no corresponde a este certificado")
	}
	if c.Llave.N.BitLen() < 2048 {
		return nil, fmt.Errorf("la llave tiene %d bits; usa una de 2048 o más", c.Llave.N.BitLen())
	}
	return c, nil
}

var reRUC = regexp.MustCompile(`\b(10|15|16|17|20)\d{9}\b`)

// Info resume el certificado para mostrarlo y decidir si sirve.
func (c *Certificado) Info() Info {
	ahora := time.Now()
	h := sha256.Sum256(c.Cert.Raw)
	sujeto := c.Cert.Subject.String()
	ruc := reRUC.FindString(sujeto + " " + c.Cert.Subject.SerialNumber)
	return Info{
		Sujeto:        sujeto,
		Emisor:        c.Cert.Issuer.String(),
		RUC:           ruc,
		Serie:         strings.ToUpper(c.Cert.SerialNumber.Text(16)),
		HuellaSHA256:  hex.EncodeToString(h[:]),
		Desde:         c.Cert.NotBefore,
		Hasta:         c.Cert.NotAfter,
		DiasRestantes: int(time.Until(c.Cert.NotAfter).Hours() / 24),
		Vigente:       ahora.After(c.Cert.NotBefore) && ahora.Before(c.Cert.NotAfter),
		Autofirmado:   bytes.Equal(c.Cert.RawIssuer, c.Cert.RawSubject),
		BitsLlave:     c.Llave.N.BitLen(),
		DePrueba:      strings.Contains(strings.ToUpper(sujeto), "PRUEBA"),
	}
}

// PEM exporta certificado y llave (PKCS#8). Solo para guardarlo cifrado.
func (c *Certificado) PEM() []byte {
	var b bytes.Buffer
	_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: c.Cert.Raw})
	for _, x := range c.Cadena {
		_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: x.Raw})
	}
	k, _ := x509.MarshalPKCS8PrivateKey(c.Llave)
	_ = pem.Encode(&b, &pem.Block{Type: "PRIVATE KEY", Bytes: k})
	return b.Bytes()
}

// PFX exporta un .pfx protegido con clave (sirve para probar la subida de certificados).
func (c *Certificado) PFX(clave string) ([]byte, error) {
	return pkcs12.Modern.Encode(c.Llave, c.Cert, c.Cadena, clave)
}
