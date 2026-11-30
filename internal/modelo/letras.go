package modelo

import (
	"fmt"
	"math"
	"strings"
)

var unidades = []string{"", "UNO", "DOS", "TRES", "CUATRO", "CINCO", "SEIS", "SIETE", "OCHO", "NUEVE",
	"DIEZ", "ONCE", "DOCE", "TRECE", "CATORCE", "QUINCE", "DIECISÉIS", "DIECISIETE", "DIECIOCHO", "DIECINUEVE",
	"VEINTE", "VEINTIUNO", "VEINTIDÓS", "VEINTITRÉS", "VEINTICUATRO", "VEINTICINCO", "VEINTISÉIS",
	"VEINTISIETE", "VEINTIOCHO", "VEINTINUEVE"}
var decenas = []string{"", "", "", "TREINTA", "CUARENTA", "CINCUENTA", "SESENTA", "SETENTA", "OCHENTA", "NOVENTA"}
var centenas = []string{"", "CIENTO", "DOSCIENTOS", "TRESCIENTOS", "CUATROCIENTOS", "QUINIENTOS", "SEISCIENTOS",
	"SETECIENTOS", "OCHOCIENTOS", "NOVECIENTOS"}

func menosDeMil(n int) string {
	if n == 0 {
		return ""
	}
	if n == 100 {
		return "CIEN"
	}
	var p []string
	if c := n / 100; c > 0 {
		p = append(p, centenas[c])
	}
	r := n % 100
	switch {
	case r == 0:
	case r < 30:
		p = append(p, unidades[r])
	default:
		d := decenas[r/10]
		if u := r % 10; u > 0 {
			d += " Y " + unidades[u]
		}
		p = append(p, d)
	}
	return strings.Join(p, " ")
}

// EnLetras escribe un entero en palabras (hasta 999 999 999).
func EnLetras(n int) string {
	if n == 0 {
		return "CERO"
	}
	var p []string
	millones, miles, resto := n/1_000_000, (n/1000)%1000, n%1000
	switch {
	case millones == 1:
		p = append(p, "UN MILLÓN")
	case millones > 1:
		p = append(p, apocopar(menosDeMil(millones))+" MILLONES")
	}
	switch {
	case miles == 1:
		p = append(p, "MIL")
	case miles > 1:
		p = append(p, apocopar(menosDeMil(miles))+" MIL")
	}
	if resto > 0 {
		p = append(p, menosDeMil(resto))
	}
	return strings.Join(p, " ")
}

// «veintiuno mil» → «veintiún mil», «uno millones» no ocurre.
func apocopar(s string) string {
	switch {
	case strings.HasSuffix(s, "VEINTIUNO"):
		return strings.TrimSuffix(s, "VEINTIUNO") + "VEINTIÚN"
	case strings.HasSuffix(s, "UNO"):
		return strings.TrimSuffix(s, "UNO") + "UN"
	}
	return s
}

// MontoEnLetras arma la leyenda 1000 que SUNAT exige: «SON CIENTO DIECIOCHO CON 50/100 SOLES».
func MontoEnLetras(monto float64, moneda string) string {
	entero := int(math.Floor(monto + 1e-9))
	cent := int(math.Round((monto - float64(entero)) * 100))
	if cent == 100 {
		entero, cent = entero+1, 0
	}
	nombre := "SOLES"
	if moneda == "USD" {
		nombre = "DÓLARES AMERICANOS"
	}
	return fmt.Sprintf("SON %s CON %02d/100 %s", EnLetras(entero), cent, nombre)
}
