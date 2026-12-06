FROM golang:1.23-alpine AS build
WORKDIR /app
COPY go.mod ./
COPY . .
RUN go test ./... && CGO_ENABLED=0 go build -trimpath -o /proxy .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /proxy /usr/local/bin/proxy
USER 65532:65532
EXPOSE 8000
ENTRYPOINT ["proxy"]
