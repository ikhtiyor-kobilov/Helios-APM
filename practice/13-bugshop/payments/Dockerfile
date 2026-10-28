FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod main.go ./
RUN GOTOOLCHAIN=local go mod tidy && CGO_ENABLED=0 GOTOOLCHAIN=local go build -o /payments .

FROM alpine:3.20
COPY --from=build /payments /payments
EXPOSE 7000
CMD ["/payments"]
