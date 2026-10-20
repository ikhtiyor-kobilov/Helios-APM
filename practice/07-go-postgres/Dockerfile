FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
# go.sum yo'q — tidy yuklab, o'zi yaratadi.
RUN go mod tidy && CGO_ENABLED=0 go build -o /bank .

FROM alpine:3.20
COPY --from=build /bank /bank
CMD ["/bank"]
