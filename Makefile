.PHONY: build test vet fmt run docker

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/mailjp ./cmd/mailjp

test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

docker:
	docker build -t mailjp:latest .

# Chạy thử trên máy: SMTP cổng 2525, web http://localhost:8080, quản trị http://localhost:8080/admin
# (mật khẩu: matkhau-thu-nghiem). reCAPTCHA tắt khi không có key.
run:
	SMTP_ADDR=:2525 HTTP_ADDR=:8080 DB_PATH=./dev.db COOKIE_SECURE=false LOG_LEVEL=debug \
	API_KEY=dev-api-key-0123456789abcdef SESSION_SECRET=dev-session-secret-0123456789abcdef \
	ADMIN_PASSWORD_HASH='$$2a$$12$$M9dojnfamVuRzfSCVx2lHuYMl0viE4LHkjryFzvou7JB1QXdYNpuu' \
	go run ./cmd/mailjp
