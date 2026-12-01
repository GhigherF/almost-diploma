FROM golang:1.27-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -o /content ./api/

FROM alpine:latest

WORKDIR /app

RUN mkdir -p /app/uploads

COPY --from=builder /content /app/content

EXPOSE 3000

CMD ["/app/content"]
