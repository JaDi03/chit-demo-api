FROM golang:1.26.12 AS builder

ENV CGO_ENABLED=0

WORKDIR /src/app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -p 2 -trimpath -o /out/chit-demo-api .

RUN git clone --depth 1 --branch v1.9.0 https://github.com/gnolang/gno.git /src/gno && \
    cd /src/gno && \
    go build -p 2 -trimpath -o /out/gnokey ./gno.land/cmd/gnokey

FROM alpine:3.25

RUN apk add --no-cache ca-certificates && \
    adduser -D -u 10001 -H app && \
    mkdir -p /data /gnokey && \
    chown 10001:10001 /data /gnokey

COPY --from=builder /out/chit-demo-api /usr/local/bin/chit-demo-api
COPY --from=builder /out/gnokey /usr/local/bin/gnokey

USER 10001:10001
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/chit-demo-api"]
