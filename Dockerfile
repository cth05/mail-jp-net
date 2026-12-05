# Tầng 1: build file chạy tĩnh (không CGO, SQLite thuần Go)
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Bộ nhớ đệm build của Go (/root/.cache/go-build) được BuildKit giữ lại giữa các lần
# build. Lần đầu phải dịch toàn bộ (SQLite thuần Go rất nặng, vài phút trên VPS nhỏ);
# các lần sau chỉ dịch lại gói có thay đổi rồi liên kết, thường dưới 30 giây.
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mailjp ./cmd/mailjp

# Tầng 2: distroless, chạy user không phải root (uid 65532)
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mailjp /usr/local/bin/mailjp
ENV DB_PATH=/data/mailjp.db
VOLUME ["/data"]
EXPOSE 25 8080
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["mailjp", "healthcheck"]
CMD ["mailjp"]
