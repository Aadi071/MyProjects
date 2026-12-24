# Multi-stage build producing both the gateway and the echo backend in one image.
# docker-compose picks which binary to run per service via `command:`.
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/gateway ./cmd/gateway \
 && CGO_ENABLED=0 go build -o /out/echo ./cmd/echo

FROM alpine:3.20
RUN adduser -D -u 10001 app
COPY --from=build /out/gateway /out/echo /usr/local/bin/
USER app
EXPOSE 8080 9001
CMD ["gateway"]
