FROM node:26-alpine AS ui
WORKDIR /src
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/ .
RUN npm run build

FROM golang:1.27-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY internal/ internal/
COPY migrations/ migrations/
COPY --from=ui /src/dist web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /ruuvi .

FROM alpine:3.24
RUN mkdir /data && chown 10001:10001 /data
COPY --from=server /ruuvi /usr/local/bin/ruuvi
COPY --from=server /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
USER 10001:10001
ENV RUUVIDASH_ADDR=:8000
ENV RUUVIDASH_DATABASE_PATH=/data/ruuvi-v2.db
EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD wget -qO- http://127.0.0.1:8000/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/ruuvi"]
