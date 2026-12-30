FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
ARG SERVICE=gateway
RUN CGO_ENABLED=0 go build -trimpath -o /service ./cmd/${SERVICE}

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /service /service
USER 65532:65532
ENTRYPOINT ["/service"]
