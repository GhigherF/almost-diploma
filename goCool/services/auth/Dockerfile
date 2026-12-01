FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
WORKDIR /src/api
RUN CGO_ENABLED=0 go build -o /auth .

FROM alpine:3.20
WORKDIR /app
COPY --from=build /auth /app/auth
EXPOSE 8081
CMD ["/app/auth"]
