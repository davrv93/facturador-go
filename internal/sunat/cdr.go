package sunat

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
)

// CDR es la Constancia de Recepción: la respuesta firmada de SUNAT. Es un ApplicationResponse UBL.
type CDR struct {
	ID          string   `json:"id"`          // número del comprobante al que responde
	Codigo      string   `json:"codigo"`      // 0 = aceptado; 2000–3999 = rechazado; 4000+ = observación
	Descripcion string   `json:"descripcion"` // «La Factura numero F001-1, ha sido aceptada»
	Notas       []string `json:"notas"`       // observaciones (aceptado, pero corrige para la próxima)
	Fecha       string   `json:"fecha"`
	Hora        string   `json:"hora"`
	Archivo     string   `json:"archivo"`
	XML         []byte   `json:"-"`
}

// Estado traduce el código del CDR a un estado de negocio.
func (c *CDR) Estado() string {
	n, _ := strconv.Atoi(c.Codigo)
	switch {
	case n == 0 && len(c.Notas) > 0:
		return "observado"
	case n == 0:
		return "aceptado"
	case n >= 4000:
		return "observado"
	case n >= 2000:
		return "rechazado"
	}
	return "error"
}

type applicationResponse struct {
	IssueDate string   `xml:"IssueDate"`
	IssueTime string   `xml:"IssueTime"`
	Notes     []string `xml:"Note"`
	Doc       struct {
		Response struct {
			ReferenceID  string `xml:"ReferenceID"`
			ResponseCode string `xml:"ResponseCode"`
			Description  string `xml:"Description"`
		} `xml:"Response"`
	} `xml:"DocumentResponse"`
}

// LeerCDR descomprime el ZIP de SUNAT y lee el R-*.xml de adentro.
func LeerCDR(z []byte) (*CDR, error) {
	r, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		return nil, err
	}
	for _, f := range r.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".xml") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		var ar applicationResponse
		if err := xml.Unmarshal(b, &ar); err != nil {
			return nil, err
		}
		nombre := f.Name
		if i := strings.LastIndex(nombre, "/"); i >= 0 {
			nombre = nombre[i+1:]
		}
		return &CDR{
			ID: ar.Doc.Response.ReferenceID, Codigo: strings.TrimSpace(ar.Doc.Response.ResponseCode),
			Descripcion: strings.TrimSpace(ar.Doc.Response.Description), Notas: ar.Notes,
			Fecha: ar.IssueDate, Hora: ar.IssueTime, Archivo: nombre, XML: b,
		}, nil
	}
	return nil, errors.New("el ZIP del CDR no trae ningún XML")
}

// Mensaje traduce los códigos de excepción más comunes (catálogo de errores de SUNAT).
func Mensaje(codigo string) string {
	return mensajes[strings.TrimLeft(codigo, "0")]
}

var mensajes = map[string]string{
	"100":  "El sistema no puede responder su solicitud. Intente nuevamente o comuníquese con su administrador",
	"102":  "Usuario o contraseña incorrectos",
	"103":  "El usuario no está activo",
	"109":  "El sistema no puede responder su solicitud. (El servicio de autenticación no está disponible)",
	"111":  "No tiene el perfil para enviar comprobantes electrónicos",
	"127":  "El ticket no existe",
	"130":  "El sistema no puede responder su solicitud. (No se pudo obtener el ticket de proceso)",
	"131":  "El sistema no puede responder su solicitud. (No se pudo grabar el archivo en el directorio)",
	"151":  "El nombre del archivo ZIP es incorrecto",
	"154":  "El RUC del archivo no corresponde al RUC del usuario",
	"155":  "El archivo ZIP está vacío",
	"156":  "El archivo ZIP está corrupto",
	"157":  "El archivo ZIP no contiene comprobantes",
	"200":  "No se pudo procesar su solicitud. (Ocurrió un error en el batch)",
	"1032": "El comprobante fue informado previamente en una comunicación de baja",
	"1033": "El comprobante fue registrado previamente con otros datos",
	"1034": "Número de RUC del nombre del archivo no coincide con el consignado en el contenido del archivo XML",
	"2335": "El documento electrónico ingresado ha sido alterado (la firma no coincide)",
}
