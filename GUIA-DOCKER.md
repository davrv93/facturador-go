# Levantar facturador-go con Docker

facturador-go es un servidor de facturación electrónica para SUNAT. Arma el XML, lo firma, lo envía y te
devuelve la constancia (CDR) y el PDF con QR. Con Docker lo tienes funcionando en tu computadora sin
instalar Go ni nada más.

## Lo que necesitas

- **Docker Desktop** en Windows 10/11 o macOS, o Docker Engine en Linux. En Windows, el instalador activa
  WSL 2. Si te pide reiniciar, reinicia.
- **Internet:** la primera vez se bajan unos 300 MB (Go y Alpine). Después, solo para hablar con SUNAT.
- **1 GB libre en disco.** La imagen final pesa unos 26 MB.
- **El puerto 18090 libre.** Si está ocupado, mira «Si algo falla».

## Levantarlo

1. Abre Docker Desktop y espera a que diga *Engine running*.
2. Descomprime `facturador-go.zip`.
3. Abre una terminal dentro de la carpeta `facturador-go`. En Windows: clic derecho dentro de la carpeta →
   *Abrir en Terminal*.
4. Escribe:

   ```
   docker compose up -d --build
   ```

   La primera vez tarda uno o dos minutos. Las siguientes, unos segundos.
5. Abre **http://localhost:18090** en el navegador. Verás el visor con la Bodega Doña Rosa.

Para comprobarlo desde la terminal: `curl http://localhost:18090/api/salud` responde `"ok": true`.

## Lo que trae listo

Arranca en **modo demo**, con una empresa de práctica ya configurada:

| | |
|---|---|
| Empresa | Bodega Doña Rosa |
| RUC | 20000000001 |
| Ambiente | beta de SUNAT (pruebas: los comprobantes no valen ante SUNAT) |
| Usuario SOL | MODDATOS / moddatos |
| Certificado | el de prueba, ya instalado |
| Webhook | una tienda de demostración que recibe y verifica cada aviso |

## Emite tu primera boleta

**Desde el visor:** en http://localhost:18090, llena el formulario *Emitir* y pulsa el botón. Verás el
comprobante pasar por registrado → firmado → enviando → aceptado, y podrás bajar el XML, el CDR y el PDF.

**Desde PowerShell (Windows):**

```powershell
$t = (Invoke-RestMethod http://localhost:18090/api/demo).token
$boleta = @{
  tipo = "03"; serie = "BGO1"
  cliente = @{ tipo_doc = "1"; num_doc = "12345678"; razon_social = "ROSA QUISPE" }
  items = @(
    @{ codigo = "ARZ-5K";  descripcion = "Arroz extra 5 kg"; cantidad = 2; precio = 24.9 },
    @{ codigo = "LCH-400"; descripcion = "Leche 400 g";      cantidad = 6; precio = 4.2 }
  )
} | ConvertTo-Json -Depth 5
$r = Invoke-RestMethod -Method Post http://localhost:18090/api/comprobantes `
  -Headers @{ Authorization = "Bearer $t" } -ContentType "application/json; charset=utf-8" `
  -Body ([Text.Encoding]::UTF8.GetBytes($boleta))
"$($r.numero): $($r.estado)"
Invoke-WebRequest "http://localhost:18090/api/documentos/$($r.id)/pdf" `
  -Headers @{ Authorization = "Bearer $t" } -OutFile boleta.pdf
```

**Desde macOS, Linux o Git Bash:**

```bash
T=$(curl -s http://localhost:18090/api/demo | sed -n 's/.*"token": *"\([^"]*\)".*/\1/p')
curl -s -X POST http://localhost:18090/api/comprobantes -H "Authorization: Bearer $T" \
  -d '{"tipo":"03","serie":"BGO1","cliente":{"tipo_doc":"1","num_doc":"12345678","razon_social":"ROSA QUISPE"},
       "items":[{"codigo":"ARZ-5K","descripcion":"Arroz extra 5 kg","cantidad":2,"precio":24.9}]}'
```

Los precios van **con IGV**: el servidor separa la base y el impuesto.

**El recorrido completo** (boleta, factura, archivos, anulación, webhooks y certificado) está en
`./probar.sh`. Corre en macOS, Linux o Git Bash y necesita `python3`.

## La demo de «cambia una letra»

```
docker compose exec facturador /facturador alterar
```

Firma una boleta, cambia «Arroz» por «Arros» después de firmar y la envía. SUNAT la rechaza con el código
**2335**: el documento fue alterado. Con `-modo firma` se altera la firma en vez del texto.

## Modo lupa

Pulsa **🔍 Lupa** en la barra de arriba, o la tecla **L**, y pasa el mouse por cualquier parte del visor. En
las pestañas *XML firmado*, *CDR* y *SOAP* te explica cada etiqueta y lee su valor. Por ejemplo, `01` en
`cbc:InvoiceTypeCode` es «Factura», `0101` en `listID` es «Venta interna» y `ds:DigestValue` es el hash que
sale en el PDF.

## Emitir una nota de crédito

En *Emitir* elige **Nota de crédito**, escoge el comprobante aceptado y pulsa *Preparar la nota de crédito*.
También puedes hacerlo desde el detalle de una boleta o factura, con *Emitir nota de crédito…*. El asistente:

1. te pregunta qué pasó: anulación, devolución total o por ítem, descuento, disminución del valor u otros
   (catálogo 09 de SUNAT);
2. te deja marcar qué se resta, sean productos, cantidades o montos, y no deja pasar del total;
3. te muestra la base, el IGV y en cuánto queda el comprobante, y la firma y la envía.

Con el motivo 01 (anulación de la operación), el comprobante original queda **anulado**.

## Comandos del día a día

| Para | Comando |
|---|---|
| Ver si está corriendo | `docker compose ps` |
| Ver lo que está pasando | `docker compose logs -f` (sales con Ctrl+C) |
| Apagarlo | `docker compose stop` |
| Volver a encenderlo | `docker compose start` |
| Quitar el contenedor (los comprobantes se quedan) | `docker compose down` |
| Aplicar un cambio en el código | `docker compose up -d --build` |
| Sacar una copia de los datos | `docker compose cp facturador:/datos ./respaldo-datos` |
| **Borrar todo**, comprobantes incluidos | `docker compose down -v` |

## Dónde quedan los datos

En el volumen de Docker `datos`, que dentro del contenedor es `/datos`:

- `.llave-maestra`: cifra las claves SOL y los certificados guardados. **Si la pierdes, no se pueden leer.**
- `.token-admin` y `.token-demo`: los tokens de acceso.
- `empresas/<ruc>/documentos/<comprobante>/`: el JSON, el XML firmado, el ZIP y el CDR de cada comprobante.

Los datos sobreviven a `stop`, `down` y a reconstruir la imagen. Solo `down -v` los borra.

## Usarlo con tu propia empresa

Hazlo solo si tu empresa ya es emisor electrónico ante SUNAT y tienes un **certificado digital real** (en
producción el servidor rechaza los autofirmados) y un **usuario SOL secundario**.

1. En `docker-compose.yml`, quita el `#` de la línea `command: ["-demo=false"]` y vuelve a levantarlo con
   `docker compose up -d --build`.
2. Lee tu token de administrador:

   ```
   docker compose exec facturador cat /datos/.token-admin
   ```

3. Crea tu empresa, primero en **beta**:

   ```bash
   curl -s -X POST http://localhost:18090/api/empresas -H "Authorization: Bearer <token-admin>" -d '{
     "ruc": "20XXXXXXXXX", "razon_social": "MI EMPRESA S.A.C.", "nombre_comercial": "MI TIENDA",
     "direccion": {"ubigeo": "150101", "departamento": "LIMA", "provincia": "LIMA", "distrito": "LIMA",
                   "direccion": "AV. EJEMPLO 123", "cod_local": "0000", "codigo_pais": "PE"},
     "ambiente": "beta", "usuario_sol": "TUUSUARIO", "clave_sol": "tu-clave"}'
   ```

   La respuesta trae el **token de tu empresa**. Guárdalo: no se vuelve a mostrar.
4. Sube tu certificado:

   ```bash
   curl -s -X POST http://localhost:18090/api/certificado -H "Authorization: Bearer <token-empresa>" \
     -F archivo=@mi-certificado.pfx -F clave=<clave-del-pfx>
   ```

5. Emite en beta hasta que todo salga aceptado. Recién entonces pasa a producción:

   ```bash
   curl -s -X PUT http://localhost:18090/api/empresa -H "Authorization: Bearer <token-empresa>" \
     -d '{"ambiente": "produccion"}'
   ```

Antes de producción, guarda una copia de `/datos` en un lugar seguro. Ahí están tu llave maestra, tu
certificado y tus comprobantes.

## Si algo falla

| Lo que ves | Qué hacer |
|---|---|
| `port is already allocated` | El 18090 está ocupado. En `docker-compose.yml` cambia `"18090:18090"` por `"18091:18090"` y abre http://localhost:18091 |
| `Cannot connect to the Docker daemon` o `pipe ... not found` | Docker Desktop no está abierto. Ábrelo y espera *Engine running* |
| El visor no carga justo después de levantarlo | Espera 5 segundos y recarga |
| SUNAT responde 401 | Beta pide pausa entre envíos. Espera unos segundos y reenvía |
| Error 2335 sin haber usado `alterar` | Algo cambió el XML después de firmarlo. Vuelve a emitir |

## Qué no hace

Guía de remisión, nota de débito, retenciones y percepciones. Tampoco usa la cola de SUNAT: las boletas se
envían una por una y se anulan con una nota de crédito motivo 01 (`POST /api/documentos/{id}/anular`).
