# Tầng 1: build file chạy tĩnh (không CGO, SQLite thuần Go)
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mailjp ./cmd/mailjp

# Tầng 2: distroless, chạy user không phải root (uid 65532)
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mailjp /usr/local/bin/mailjp
ENV DB_PATH=/data/mailjp.db
VOLUME ["/data"]
EXPOSE 25 8080
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["mailjp", "healthcheck"]
CMD ["mailjp"]
