FROM golang:1.23-alpine AS builder

RUN apk add --no-cache gcc musl-dev

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=1 go build -ldflags "-X main.version=$(cat VERSION 2>/dev/null || echo dev)" -trimpath -o /rhcode ./cmd/rhcode

FROM alpine:3.19

RUN apk add --no-cache ca-certificates

COPY --from=builder /rhcode /usr/local/bin/rhcode

EXPOSE 8080

ENTRYPOINT ["rhcode"]
CMD ["start"]
