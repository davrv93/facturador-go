#!/usr/bin/env bash
# Despliega facturador-go en el EC2 del LMS (3.151.56.55) detrás de https://jmd-learn.online/facturador/.
#   LLAVE=~/Downloads/curdilmer.pem ./despliegue/desplegar.sh
# Datos en /home/ubuntu/facturador/datos (llave maestra, empresas, comprobantes). No se tocan al redesplegar.
# nginx: /etc/nginx/snippets/facturador.conf, incluido en /etc/nginx/sites-enabled/jmd-learn antes de
# tienda-sol.conf, con copia de respaldo y nginx -t antes de recargar.
set -euo pipefail
cd "$(dirname "$0")/.."
LLAVE=${LLAVE:?LLAVE=ruta de la llave}
H=ubuntu@3.151.56.55
export PATH=/opt/homebrew/bin:$PATH
gofmt -l . | (! grep .) && go vet ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /tmp/facturador-linux ./cmd/facturador
ssh -i "$LLAVE" $H 'mkdir -p ~/facturador/build ~/facturador/datos'
scp -q -i "$LLAVE" /tmp/facturador-linux $H:facturador/build/facturador
scp -q -i "$LLAVE" despliegue/Dockerfile despliegue/nginx.conf $H:facturador/build/
ssh -i "$LLAVE" $H bash -s <<'REMOTO'
set -euo pipefail
cd ~/facturador/build && chmod 755 facturador && sudo chown 65534:65534 ~/facturador/datos
sudo docker build -q -t facturador:1 . >/dev/null
sudo docker rm -f facturador >/dev/null 2>&1 || true
sudo docker run -d --name facturador --restart unless-stopped --memory 128m --memory-swap 160m \
  -v /home/ubuntu/facturador/datos:/datos -p 127.0.0.1:18090:18090 facturador:1 >/dev/null
if ! sudo test -e /etc/nginx/snippets/facturador.conf; then
  sudo install -m 644 nginx.conf /etc/nginx/snippets/facturador.conf
  sudo cp -p /etc/nginx/sites-enabled/jmd-learn "/tmp/jmd-learn.antes-facturador-$(date +%s)"
  sudo python3 - <<'PY'
from pathlib import Path
p = Path('/etc/nginx/sites-enabled/jmd-learn'); assert p.is_file() and not p.is_symlink()
s = p.read_text(); marca = '    include /etc/nginx/snippets/tienda-sol.conf;'
assert marca in s and 'facturador.conf' not in s
p.write_text(s.replace(marca, '    include /etc/nginx/snippets/facturador.conf;\n' + marca, 1))
PY
  sudo nginx -t && sudo systemctl reload nginx
else
  sudo install -m 644 nginx.conf /etc/nginx/snippets/facturador.conf && sudo nginx -t && sudo systemctl reload nginx
fi
for i in $(seq 1 20); do curl -fsS -o /dev/null http://127.0.0.1:18090/api/salud && break; sleep 1; done
curl -s -o /dev/null -w 'directo: %{http_code}\n' http://127.0.0.1:18090/api/salud
curl -s -o /dev/null -w 'por nginx sin sesión (debe ser 401): %{http_code}\n' https://jmd-learn.online/facturador/api/salud
sudo docker ps --filter name=facturador --format '{{.Names}} {{.Status}}'
REMOTO
