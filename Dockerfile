FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
ENV CGO_ENABLED=0
RUN go test -mod=readonly ./... && go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/pg-mcp ./cmd/pg-mcp

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/pg-mcp /pg-mcp
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/pg-mcp"]
CMD ["-config", "/etc/pg-mcp/config.yaml"]
