FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /chaoslab ./cmd/chaoslab
FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 lab && mkdir /data && chown lab /data
COPY --from=builder /chaoslab /usr/local/bin/chaoslab
USER lab
ENTRYPOINT ["chaoslab"]
CMD ["serve","--data","/data"]
