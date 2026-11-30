# Se construye en el servidor con el binario ya compilado (GOOS=linux GOARCH=amd64 CGO_ENABLED=0).
# alpine trae los certificados raíz que hacen falta para hablar HTTPS con SUNAT.
FROM alpine:3.22
COPY facturador /facturador
USER 65534:65534
EXPOSE 18090
ENTRYPOINT ["/facturador", "servir", "-datos", "/datos", "-puerto", "18090"]
