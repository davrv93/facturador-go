// facturador: servidor de facturación electrónica para SUNAT escrito en Go (un port de Greenter).
//
//	facturador servir     [-puerto 18090] [-datos ./datos] [-demo]
//	facturador pfx-prueba [-salida prueba.pfx] [-clave 1234]   exporta el certificado de prueba como .pfx
//	facturador alterar    [-modo texto|firma]                  firma una boleta, la altera y la envía a beta
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"facturador/internal/almacen"
	"facturador/internal/api"
	"facturador/internal/certificado"
	"facturador/internal/eventos"
	"facturador/internal/firma"
	"facturador/internal/modelo"
	"facturador/internal/servicio"
	"facturador/internal/sunat"
	"facturador/internal/ubl"
	"facturador/internal/webhook"
	"facturador/web"
)

// Empresa de demostración: la bodega del curso, en el ambiente beta de SUNAT.
var bodega = modelo.Empresa{RUC: "20000000001", RazonSocial: "BODEGA DOÑA ROSA E.I.R.L.", NombreComercial: "Bodega Doña Rosa",
	Direccion: modelo.Direccion{Ubigeo: "150101", Departamento: "LIMA", Provincia: "LIMA", Distrito: "LIMA",
		Direccion: "AV. LOS OLIVOS 123", CodLocal: "0000", CodigoPais: "PE"}, Telefono: "986149476"}

func main() {
	cmd := "servir"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "servir":
		servir(args)
	case "pfx-prueba":
		pfxPrueba(args)
	case "alterar":
		alterar(args)
	default:
		fmt.Fprintln(os.Stderr, "comandos: servir, pfx-prueba, alterar")
		os.Exit(2)
	}
}

func servir(args []string) {
	fs := flag.NewFlagSet("servir", flag.ExitOnError)
	puerto := fs.Int("puerto", 18090, "puerto HTTP")
	datos := fs.String("datos", "datos", "carpeta de datos")
	demo := fs.Bool("demo", true, "crea la Bodega Doña Rosa en beta y entrega su token en /api/demo")
	_ = fs.Parse(args)

	alm, err := almacen.Abrir(*datos)
	if err != nil {
		log.Fatal(err)
	}
	bus := eventos.NuevoBus()
	svc := servicio.Nuevo(alm, bus)
	desp := webhook.Nuevo(alm)
	a := &api.API{Svc: svc, Alm: alm, Bus: bus, Despachador: desp, Web: web.FS, Inicio: time.Now(),
		TokenAdmin: secreto(*datos, ".token-admin", "FACTURADOR_ADMIN", "adm_")}
	if *demo {
		a.TokenDemo = prepararDemo(svc, a, *datos, *puerto)
	}

	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer parar()
	go desp.Escuchar(ctx, bus)
	go svc.Vigilar(ctx, 10*time.Second)

	srv := &http.Server{Addr: fmt.Sprintf(":%d", *puerto), Handler: a.Rutas(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Printf("facturador-go escuchando en http://localhost:%d  (datos: %s)", *puerto, *datos)
	if a.TokenDemo != "" {
		log.Printf("demo: Bodega Doña Rosa · RUC %s · beta · token %s", bodega.RUC, a.TokenDemo)
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// secreto lee un token de una variable de entorno o de un archivo; si no hay, lo crea.
func secreto(dir, archivo, env, prefijo string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	ruta := filepath.Join(dir, archivo)
	if b, err := os.ReadFile(ruta); err == nil {
		return strings.TrimSpace(string(b))
	}
	t := almacen.NuevoToken(prefijo)
	_ = os.WriteFile(ruta, []byte(t), 0o600)
	return t
}

func prepararDemo(svc *servicio.Servicio, a *api.API, dir string, puerto int) string {
	ruta := filepath.Join(dir, ".token-demo")
	if b, err := os.ReadFile(ruta); err == nil {
		if _, err := svc.Alm.Empresa(bodega.RUC); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	emp, token, err := svc.CrearEmpresa(bodega, "beta", "MODDATOS", "moddatos")
	if err != nil {
		log.Printf("demo: %v", err)
		return ""
	}
	if _, err := svc.UsarCertificadoPrueba(emp); err != nil {
		log.Printf("demo: certificado de prueba: %v", err)
	}
	_ = os.WriteFile(ruta, []byte(token), 0o600)
	url := fmt.Sprintf("http://127.0.0.1:%d/demo/tienda/webhook", puerto)
	if _, _, err := a.NuevoWebhook(bodega.RUC, url, []string{"*"}); err != nil {
		log.Printf("demo: webhook: %v", err)
	}
	return token
}

func pfxPrueba(args []string) {
	fs := flag.NewFlagSet("pfx-prueba", flag.ExitOnError)
	salida := fs.String("salida", "certificado-prueba.pfx", "archivo .pfx de salida")
	clave := fs.String("clave", "1234", "clave del .pfx")
	_ = fs.Parse(args)
	c, err := certificado.Prueba()
	if err != nil {
		log.Fatal(err)
	}
	b, err := c.PFX(*clave)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*salida, b, 0o600); err != nil {
		log.Fatal(err)
	}
	i := c.Info()
	fmt.Printf("%s (clave %q)\n  %s\n  vigente hasta %s · %d bits · autofirmado: %v\n",
		*salida, *clave, i.Sujeto, i.Hasta.Format("02-01-2006"), i.BitsLlave, i.Autofirmado)
}

// alterar demuestra para qué sirve la firma: cambia una letra (o la firma) y SUNAT lo rechaza.
func alterar(args []string) {
	fs := flag.NewFlagSet("alterar", flag.ExitOnError)
	modo := fs.String("modo", "texto", "texto: cambia «Arroz» por «Arros» · firma: cambia la firma · nada: no cambia nada")
	_ = fs.Parse(args)
	cert, _ := certificado.Prueba()
	c := &modelo.Comprobante{Tipo: modelo.Boleta, Serie: "BGO1", Correlativo: int(time.Now().Unix()%9_000_000) + 1,
		Cliente: modelo.Cliente{TipoDoc: modelo.DocSinDoc, RazonSocial: "CLIENTES VARIOS"},
		Items:   []modelo.Item{{Descripcion: "Arroz Costeño extra 5 kg", Cantidad: 1, Precio: 24.90}}}
	c.Completar()
	r, err := firma.Firmar(ubl.Factura(bodega, c), cert, ubl.IDFirma)
	if err != nil {
		log.Fatal(err)
	}
	xml := r.XML
	switch *modo {
	case "texto":
		xml = bytes.Replace(xml, []byte("Arroz"), []byte("Arros"), 1)
		fmt.Println("Cambio: «Arroz» → «Arros» después de firmar")
	case "firma":
		xml = bytes.Replace(xml, []byte("<ds:SignatureValue>"+r.SignatureValue[:4]), []byte("<ds:SignatureValue>AAAA"), 1)
		fmt.Println("Cambio: los 4 primeros caracteres de la firma")
	default:
		fmt.Println("Sin cambios")
	}
	res, err := sunat.NuevoCliente(sunat.BetaFE, bodega.RUC, "MODDATOS", "moddatos").
		EnviarComprobante(context.Background(), c.Nombre(bodega.RUC), xml)
	switch {
	case err != nil:
		fmt.Println("Error de red:", err)
	case res.Fault != nil:
		fmt.Printf("SUNAT rechaza → %s: %s\n", res.Fault.Codigo, res.Fault.Mensaje)
	default:
		fmt.Printf("SUNAT → CDR %s: %s\n", res.CDR.Codigo, res.CDR.Descripcion)
	}
}
