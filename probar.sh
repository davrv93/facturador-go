#!/usr/bin/env bash
# Recorrido completo contra un servidor en marcha (modo demo) y SUNAT beta:
# validación, boleta, factura, archivos (XML, CDR, PDF), anulación con nota de crédito, webhooks firmados y
# certificado .pfx. Todo síncrono (sendBill): el servidor no usa la cola de SUNAT.
# Uso: ./probar.sh [http://127.0.0.1:18090] [carpeta-salida]
set -euo pipefail
B=${1:-http://127.0.0.1:18090}
OUT=${2:-$(mktemp -d)}
mkdir -p "$OUT"
j() { python3 -c "import json,sys; d=json.load(sys.stdin); $1"; }

curl -sf "$B/api/salud" | j 'print("salud:", d["servicio"], "· demo", d["demo"])'
T=$(curl -sf "$B/api/demo" | j 'print(d["token"])')
H="Authorization: Bearer $T"
echo "token de la demo: ${T:0:7}…"

echo; echo "1) Un comprobante inválido no gasta número ni llama a SUNAT"
curl -s -X POST "$B/api/comprobantes" -H "$H" -d '{"tipo":"01","serie":"BGO1","cliente":{"tipo_doc":"1","num_doc":"123","razon_social":""},"items":[{"descripcion":"x","cantidad":0,"precio":5}]}' |
  j 'print("  ", d["error"]); [print("   -", x) for x in d.get("detalles", [])]'

echo; echo "2) Boleta a una persona con DNI"
curl -s -X POST "$B/api/comprobantes" -H "$H" -d '{"tipo":"03","serie":"BGO1","cliente":{"tipo_doc":"1","num_doc":"12345678","razon_social":"ROSA QUISPE"},"items":[{"codigo":"ARZ-5K","descripcion":"Arroz Costeño extra 5 kg","cantidad":2,"precio":24.9},{"codigo":"LCH-400","descripcion":"Leche Gloria azul 400 g","cantidad":6,"precio":4.2}]}' > "$OUT/boleta.json"
j 'print("  ", d["numero"], "→", d["estado"], "·", (d.get("cdr") or {}).get("descripcion"), "· recorrido:", " → ".join(p["estado"] for p in d["historial"]))' < "$OUT/boleta.json"

echo; echo "3) Factura a una empresa con RUC"
curl -s -X POST "$B/api/comprobantes" -H "$H" -d '{"tipo":"01","serie":"FGO1","cliente":{"tipo_doc":"6","num_doc":"20123456789","razon_social":"EMPRESA DE PRUEBA S.A.C."},"items":[{"codigo":"ACT-1L","descripcion":"Aceite Primor 1 L","cantidad":12,"precio":11.5},{"codigo":"AZU-1K","descripcion":"Azúcar rubia 1 kg","cantidad":10,"precio":4.3}]}' > "$OUT/factura.json"
j 'print("  ", d["numero"], "→", d["estado"], "·", (d.get("cdr") or {}).get("descripcion"))' < "$OUT/factura.json"
FID=$(j 'print(d["id"])' < "$OUT/factura.json")
FNUM=$(j 'print(d["numero"])' < "$OUT/factura.json")

echo; echo "4) Los archivos de la factura"
for a in xml zip cdr cdr.zip pdf "pdf?formato=ticket"; do
  printf '   %-20s ' "$a"; curl -s -o /dev/null -w '%{http_code} %{content_type} %{size_download} B\n' "$B/api/documentos/$FID/$a" -H "$H"
done
curl -s "$B/api/documentos/$FID/xml" -H "$H" -o "$OUT/$FID.xml"
curl -s "$B/api/documentos/$FID/cdr" -H "$H" -o "$OUT/R-$FID.xml"
curl -s "$B/api/documentos/$FID/pdf" -H "$H" -o "$OUT/$FID.pdf"
curl -s "$B/api/documentos/$FID/pdf?formato=ticket" -H "$H" -o "$OUT/$FID-ticket.pdf"

echo; echo "5) Anular la factura: nota de crédito 01 síncrona, sin cola"
curl -s -X POST "$B/api/documentos/$FID/anular" -H "$H" -d '{"motivo":"ANULACION DE LA OPERACION"}' |
  j 'print("   nota", d.get("numero"), "→", d.get("estado"), "·", (d.get("cdr") or {}).get("descripcion"), d.get("error") or "")'
curl -s "$B/api/documentos/$FID" -H "$H" | j 'print("   factura", d["numero"], "→", d["estado"], "·", d["ultimo_paso"])'
curl -s -X POST "$B/api/documentos/$FID/anular" -H "$H" | j 'print("   anularla otra vez →", d.get("error"))'

sleep 2
echo; echo "6) Webhooks: lo que el servidor avisó y lo que la tienda verificó"
curl -s "$B/api/entregas" -H "$H" | j 'print("   entregas:", len(d), "· todas 2xx:", all(200 <= e["status"] < 300 for e in d))'
curl -s "$B/api/demo/recibidos" -H "$H" | j 'print("   recibidos:", len(d), "· con firma HMAC válida:", sum(1 for x in d if x["firma_valida"]))'

echo; echo "7) Certificado: subir un .pfx con clave equivocada y con la correcta"
DIR=$(cd "$(dirname "$0")" && pwd)
"$DIR/bin/facturador" pfx-prueba -salida "$OUT/prueba.pfx" -clave 1234 > /dev/null
curl -s -X POST "$B/api/certificado" -H "$H" -F archivo=@"$OUT/prueba.pfx" -F clave=mala | j 'print("   clave mala →", d.get("error"))'
curl -s -X POST "$B/api/certificado" -H "$H" -F archivo=@"$OUT/prueba.pfx" -F clave=1234 | j 'print("   clave buena →", d["sujeto"], "· vigente", d["vigente"], "·", d["dias_restantes"], "días")'

echo; echo "Archivos en $OUT"
