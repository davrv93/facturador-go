# facturador-go construido desde el código fuente: no hace falta tener Go instalado.
#   docker compose up -d --build      → http://localhost:18090
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/facturador ./cmd/facturador

# alpine trae los certificados raíz que hacen falta para hablar HTTPS con SUNAT.
FROM alpine:3.22
RUN mkdir /datos && chown 65534:65534 /datos
COPY --from=build /out/facturador /facturador
USER 65534:65534
VOLUME /datos
EXPOSE 18090
ENTRYPOINT ["/facturador", "servir", "-datos", "/datos", "-puerto", "18090"]
