// Package xmlc arma XML directamente en forma canónica (C14N 1.0 inclusiva, sin comentarios).
//
// ¿Por qué? La firma digital de SUNAT (XMLDSig) no firma «el archivo»: firma su forma canónica,
// una manera única de escribir el mismo XML (atributos ordenados, sin <x/>, sin CDATA, escapes fijos).
// Si el servidor escribe el XML ya en esa forma, lo que se firma y lo que se guarda son los mismos
// bytes, y no hace falta una librería de canonicalización. Reglas que cumple:
//   - los espacios de nombres se declaran solo en la raíz, ordenados (el de por defecto primero);
//   - los atributos van ordenados por nombre;
//   - los elementos vacíos se escriben <a></a>, nunca <a/>;
//   - el texto escapa & < > y \r; los atributos escapan & < " \t \n \r;
//   - sin espacios ni saltos entre etiquetas.
package xmlc

import (
	"bytes"
	"sort"
	"strings"
)

// Nodo es un elemento XML. Se arma con E (contenedor) y T (hoja con texto).
type Nodo struct {
	Nombre string
	ns     [][2]string // (prefijo, uri); solo en la raíz
	attrs  [][2]string
	texto  string
	hijos  []*Nodo
	crudo  []byte // XML ya canónico que se inserta tal cual (la firma)
}

// E crea un elemento con hijos. Los hijos nil se ignoran, así los opcionales se escriben en línea.
func E(nombre string, hijos ...*Nodo) *Nodo {
	return (&Nodo{Nombre: nombre}).Con(hijos...)
}

// T crea un elemento con texto y atributos en pares nombre, valor.
func T(nombre, texto string, attrs ...string) *Nodo {
	n := &Nodo{Nombre: nombre, texto: texto}
	for i := 0; i+1 < len(attrs); i += 2 {
		n.attrs = append(n.attrs, [2]string{attrs[i], attrs[i+1]})
	}
	return n
}

// Si devuelve n solo si c es verdadero (para elementos opcionales).
func Si(c bool, n func() *Nodo) *Nodo {
	if !c {
		return nil
	}
	return n()
}

// Crudo envuelve XML ya canónico para insertarlo dentro de otro nodo.
func Crudo(b []byte) *Nodo { return &Nodo{crudo: b} }

// Con agrega hijos (ignora los nil).
func (n *Nodo) Con(hijos ...*Nodo) *Nodo {
	for _, h := range hijos {
		if h != nil {
			n.hijos = append(n.hijos, h)
		}
	}
	return n
}

// Attr agrega un atributo.
func (n *Nodo) Attr(nombre, valor string) *Nodo {
	n.attrs = append(n.attrs, [2]string{nombre, valor})
	return n
}

// DeclararNS declara un espacio de nombres (prefijo "" = por defecto). Úsalo solo en la raíz.
func (n *Nodo) DeclararNS(prefijo, uri string) *Nodo {
	n.ns = append(n.ns, [2]string{prefijo, uri})
	return n
}

// NS devuelve los espacios de nombres declarados, en el orden canónico.
func (n *Nodo) NS() [][2]string {
	out := append([][2]string(nil), n.ns...)
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// Buscar devuelve el primer descendiente (o el mismo nodo) con ese nombre.
func (n *Nodo) Buscar(nombre string) *Nodo {
	if n.Nombre == nombre {
		return n
	}
	for _, h := range n.hijos {
		if r := h.Buscar(nombre); r != nil {
			return r
		}
	}
	return nil
}

// Quitar elimina los hijos crudos (la firma). Sirve para volver a calcular el resumen.
func (n *Nodo) Quitar() {
	var quedan []*Nodo
	for _, h := range n.hijos {
		if h.crudo == nil {
			quedan = append(quedan, h)
		}
	}
	n.hijos = quedan
}

// Bytes devuelve la forma canónica del nodo.
func (n *Nodo) Bytes() []byte {
	var b bytes.Buffer
	n.escribir(&b)
	return b.Bytes()
}

// Documento devuelve el archivo completo: declaración XML + nodo canónico.
func (n *Nodo) Documento() []byte {
	return append([]byte("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n"), n.Bytes()...)
}

func (n *Nodo) escribir(b *bytes.Buffer) {
	if n.crudo != nil {
		b.Write(n.crudo)
		return
	}
	b.WriteByte('<')
	b.WriteString(n.Nombre)
	b.WriteString(DeclaracionesNS(n.NS()))
	attrs := append([][2]string(nil), n.attrs...)
	sort.Slice(attrs, func(i, j int) bool { return attrs[i][0] < attrs[j][0] })
	for _, a := range attrs {
		b.WriteByte(' ')
		b.WriteString(a[0])
		b.WriteString(`="`)
		b.WriteString(EscAttr(a[1]))
		b.WriteByte('"')
	}
	b.WriteByte('>')
	b.WriteString(EscTexto(n.texto))
	for _, h := range n.hijos {
		h.escribir(b)
	}
	b.WriteString("</")
	b.WriteString(n.Nombre)
	b.WriteByte('>')
}

// DeclaracionesNS escribe xmlns y xmlns:p en el orden recibido (ya ordenado).
func DeclaracionesNS(ns [][2]string) string {
	var b strings.Builder
	for _, d := range ns {
		if d[0] == "" {
			b.WriteString(` xmlns="`)
		} else {
			b.WriteString(` xmlns:` + d[0] + `="`)
		}
		b.WriteString(EscAttr(d[1]))
		b.WriteByte('"')
	}
	return b.String()
}

var escTexto = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#xD;")
var escAttr = strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;", "\t", "&#x9;", "\n", "&#xA;", "\r", "&#xD;")

// EscTexto escapa texto según C14N.
func EscTexto(s string) string { return escTexto.Replace(s) }

// EscAttr escapa el valor de un atributo según C14N.
func EscAttr(s string) string { return escAttr.Replace(s) }
