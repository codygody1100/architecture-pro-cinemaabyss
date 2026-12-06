FROM golang:1.23-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go test ./... && CGO_ENABLED=0 go build -trimpath -o /events .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /events /usr/local/bin/events
USER 65532:65532
EXPOSE 8082
ENTRYPOINT ["events"]
