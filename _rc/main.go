// Resumen diario (RC) de las boletas de IYAMINI del día, contra SUNAT beta. Guarda XML firmado, SOAP y ticket.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"facturador/internal/certificado"
	"facturador/internal/firma"
	"facturador/internal/modelo"
	"facturador/internal/sunat"
	"facturador/internal/ubl"
)

func main() {
	out := os.Args[1]
	os.MkdirAll(out, 0o755)
	emp := modelo.Empresa{RUC: "20000000001", RazonSocial: "IYAMINI PERFUMES (DEMO)", NombreComercial: "IYAMINI"}
	hoy := time.Now()
	r := &modelo.Resumen{Correlativo: int(hoy.Unix()%900 + 1), FechaGeneracion: hoy, FechaResumen: hoy, Moneda: "PEN",
		Lineas: []modelo.LineaResumen{
			{Tipo: "03", Numero: "BIY1-4102", ClienteTipo: "1", ClienteNum: "12345678", Estado: "1", Total: 135, OpGravadas: 114.41, IGV: 20.59},
			{Tipo: "03", Numero: "BIY1-4103", ClienteTipo: "1", ClienteNum: "87654321", Estado: "1", Total: 165, OpGravadas: 139.83, IGV: 25.17},
			{Tipo: "03", Numero: "BIY1-4104", ClienteTipo: "0", ClienteNum: "-", Estado: "1", Total: 20, OpGravadas: 16.95, IGV: 3.05},
		}}
	cert, _ := certificado.Prueba()
	res, err := firma.Firmar(ubl.Resumen(emp, r), cert, ubl.IDFirma)
	if err != nil {
		panic(err)
	}
	nombre := emp.RUC + "-" + r.ID()
	os.WriteFile(filepath.Join(out, nombre+".xml"), res.XML, 0o644)
	c := sunat.NuevoCliente(sunat.BetaFE, emp.RUC, "MODDATOS", "moddatos")
	t, f, inter, err := c.EnviarResumen(context.Background(), nombre, res.XML)
	j, _ := json.MarshalIndent(map[string]any{"nombre": nombre, "ticket": t, "fault": f, "error": fmt.Sprint(err), "hash": res.Hash,
		"operacion": inter.Operacion, "http": inter.HTTPStatus, "ms": inter.Duracion.Milliseconds(), "solicitud": inter.Solicitud, "respuesta": inter.Respuesta}, "", " ")
	os.WriteFile(filepath.Join(out, "envio.json"), j, 0o644)
	fmt.Println(nombre, "ticket:", t, "fault:", f, "err:", err, "ms:", inter.Duracion.Milliseconds())
}
