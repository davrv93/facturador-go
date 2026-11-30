# facturador-go

Servidor de facturación electrónica para SUNAT escrito en Go. Reconstruye en Go lo que hace Greenter
(PHP, de Giancarlos Salas, licencia MIT): arma el XML UBL 2.1, lo firma, lo envía por SOAP, lee el CDR
y entrega la representación impresa. Encima agrega una API REST, un emisor de status en vivo
(Server-Sent Events), webhooks firmados con HMAC y un visor web. Todo cabe en un solo binario de
unos 13 MB, sin base de datos ni dependencias externas.

## Arrancar

Con Docker, sin instalar Go: `docker compose up -d --build` y abre http://localhost:18090. La guía paso a
paso está en [GUIA-DOCKER.md](GUIA-DOCKER.md).

Con Go instalado:

```bash
go build -o bin/facturador ./cmd/facturador
./bin/facturador servir            # http://localhost:18090 · datos en ./datos
./probar.sh                        # recorrido completo contra SUNAT beta
./bin/facturador alterar           # cambia «Arroz» por «Arros» después de firmar: SUNAT responde 2335
./bin/facturador pfx-prueba        # exporta el certificado de prueba como .pfx (clave 1234)
```

En modo demo (`-demo`, que viene activo) el servidor crea la **Bodega Doña Rosa**, con este perfil:
- RUC 20000000001, en el ambiente beta;
- usuario SOL `MODDATOS` y clave `moddatos`;
- el certificado de prueba ya instalado;
- un webhook hacia la tienda de demostración, que verifica cada aviso.

El visor entra solo, con el token que devuelve `/api/demo`. En producción arranca con `-demo=false`, crea las empresas con el token de administrador (`datos/.token-admin` o `FACTURADOR_ADMIN`) y define `FACTURADOR_LLAVE`.

## El visor como laboratorio

- **Modo lupa:** botón 🔍 o tecla L. Explica cada etiqueta del XML, del CDR y del SOAP, y lee su valor con los
  catálogos de SUNAT (01, 03, 05, 06, 07, 09, 16, 51 y 52). Está en `web/lupa.js`.
- **Asistente de nota de crédito:** ofrece 8 motivos del catálogo 09 (01, 02, 04, 05, 06, 07, 09 y 10). Los 8
  fueron aceptados por SUNAT beta el 16-11-2026.
  - El motivo 01 va por `/anular` y deja el original anulado.
  - Los demás van por `POST /api/comprobantes` con tipo 07.
  - El detalle de un documento trae `comprobante`, con las líneas originales.

## Arquitectura

```
tienda ──HTTP/JSON──▶ api ──▶ servicio ──▶ modelo (reglas, IGV, letras)
                              │            ubl (XML UBL 2.1 en forma canónica)
                              │            firma (XMLDSig) ◀── certificado (.pfx/.pem)
                              │            sunat (ZIP + SOAP: sendBill, sendSummary, getStatus) ──▶ SUNAT
                              │            sunat/cdr (constancia de recepción)
                              ├──▶ almacen (disco: un directorio por comprobante; secretos con AES-GCM)
                              └──▶ eventos (emisor de status) ──▶ SSE al visor · webhooks a la tienda
                                   pdf (A4 y ticket con QR) · web (visor empotrado)
```

| Paquete | Qué hace |
|---|---|
| `internal/modelo` | Factura, boleta, nota de crédito, resumen diario y baja. Calcula el IGV a partir del precio con IGV, valida antes de gastar un número y escribe el total en letras |
| `internal/xmlc` | Arma el XML directamente en forma canónica C14N, así que lo que se firma y lo que se guarda son los mismos bytes |
| `internal/ubl` | Port de las plantillas `invoice2.1`, `notacr2.1`, `summary` y `voided` de Greenter |
| `internal/firma` | XMLDSig enveloped (C14N 1.0, RSA-SHA1, igual que Greenter). La firma va en `ext:ExtensionContent` |
| `internal/certificado` | Acepta .pfx/.p12 con clave o .pem. Exige RSA de 2048 bits o más, vigente y con la llave que corresponde al certificado. Trae el certificado de prueba integrado |
| `internal/sunat` | Cliente SOAP con WS-Security (usuario SOL). Deja al menos 1,2 s entre llamadas, porque beta responde 401 si se le insiste. Lee el CDR y los faults |
| `internal/servicio` | El ciclo de vida: registrado → firmado → enviando → aceptado, observado o rechazado, y anulado. Reintenta con espera creciente |
| `internal/almacen` | Disco: `datos/empresas/<ruc>/documentos/<nombre>/` con el JSON, el XML, el ZIP y el CDR |
| `internal/eventos` y `internal/webhook` | Bus de eventos, SSE y webhooks con `X-Facturador-Firma: sha256=HMAC(secreto, fecha.cuerpo)` y reintentos a 1 s, 5 s y 25 s |
| `internal/pdf` | Representación impresa A4 y ticket de 80 mm, con QR en el formato de SUNAT y el hash |

## API

| Método y ruta | Para qué |
|---|---|
| `POST /api/comprobantes` | Emite factura (01), boleta (03) o nota de crédito (07). Con `?enviar=false` solo firma |
| `GET /api/documentos` · `GET /api/documentos/{id}` | Lista y detalle, con historial y el SOAP intercambiado |
| `GET /api/documentos/{id}/xml` · `zip` · `cdr` · `cdr.zip` · `pdf?formato=a4\|ticket` | Archivos del comprobante |
| `POST /api/documentos/{id}/enviar` | Reenvía a SUNAT |
| `POST /api/documentos/{id}/anular` | Anula una factura o boleta aceptada con una nota de crédito motivo 01, que sale en el acto |
| `GET /api/eventos?token=` | Emisor de status en vivo (SSE) |
| `GET` · `POST /api/webhooks` · `DELETE /api/webhooks/{id}` · `POST /api/webhooks/{id}/probar` · `GET /api/entregas` | Webhooks y su registro |
| `GET` · `POST /api/certificado` · `POST /api/certificado/prueba` | Ver, subir o usar el certificado de prueba |
| `GET` · `PUT /api/empresa` · `POST /api/empresas` (admin) | Datos del emisor, ambiente y usuario SOL |

## Las tres partes del curso «Tienda web con facturación»

1. **Hoy:** de la venta al XML firmado. Cubre la API, las reglas e IGV, el XML UBL 2.1, la firma y los certificados.
2. **Lunes 23:** hablar con SUNAT. Cubre el ZIP y el SOAP, el CDR, el emisor de status y los webhooks.
3. **Lunes 30:** lo que ve el cliente. Cubre el PDF con QR, el visor y la anulación con nota de crédito.

## En el LMS (clase en vivo)

Está desplegado en **https://jmd-learn.online/facturador/**, en el EC2 del LMS, y solo responde a quien tiene sesión en el LMS: nginx le pregunta a `/api/v1/me` antes de dejar pasar.
- **El visor completo:** `/facturador/`.
- **Lo que usan los alumnos:** la escena `07b-emite-tu-boleta` de Tienda web tw-01. Emiten una boleta con sus fichas, ven el viaje estación por estación, descargan el PDF y prueban «¿Y si cambio una letra?» (`POST /api/demo/alterar`).
- **Para redesplegar:** `LLAVE=~/Downloads/curdilmer.pem ./despliegue/desplegar.sh`. Los datos quedan en `/home/ubuntu/facturador/datos` y no se tocan.
- **Límite de envíos:** 12 por minuto por IP y 600 por día.
- **Cuidado al comprobar la sesión:** nginx no debe pasar la cabecera `Authorization` al LMS. Si la pasa, el LMS lee el token `fgo_…` como suyo y responde 401.

## Sin colas

El servidor no usa la cola asíncrona de SUNAT (`sendSummary` con ticket). Todo va por `sendBill`, que responde en el acto:
- **Boletas:** se envían una por una, igual que las facturas. No hace falta el resumen diario.
- **Anular:** con una nota de crédito motivo 01, «anulación de la operación», por el total. Si SUNAT la acepta, el original queda `anulado` y se avisa por webhook (`comprobante.anulado`).

El 16-11-2026, la cola de SUNAT beta respondía 0135, «No se pudo encolar el pedido», a cualquier resumen o baja:
- con cualquier nombre de archivo y cualquier RUC;
- también con Greenter original en PHP.

El XML del resumen diario y de la baja se queda en `ubl` y `sunat` como parte del port, y SUNAT ya lo valida, pero el servidor no lo usa.

## Estado (16-11-2026)

Probado contra SUNAT beta:
- **Boleta, factura y nota de crédito:** aceptadas (CDR 0). Una emisión completa tarda unos 34 ms.
- **Anular una factura y una boleta:** las dos notas de crédito salieron aceptadas.
- **XML alterado después de firmar:** rechazado con 2335, «Incorrect reference digest value».
- **Firma cambiada:** rechazada con 2335, «RSA signature did not verify».

Fuera de alcance:
- guía de remisión (API REST con OAuth);
- nota de débito;
- retenciones y percepciones;
- la consulta de CDR (`billConsultService`, que no existe en beta).
