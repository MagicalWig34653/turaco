# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
ARG TARGETOS=linux TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/turaco-api ./backend/cmd/turaco-api

FROM alpine:3.25
RUN addgroup -S -g 10001 app && adduser -S -u 10001 -G app app
COPY --from=build /out/turaco-api /usr/local/bin/turaco-api
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/turaco-api"]
