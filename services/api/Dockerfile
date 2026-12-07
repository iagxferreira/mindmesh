# Build context is the repository root, for the shared module replace:
#   docker build -f services/api/Dockerfile .
FROM golang:1.27.2-trixie@sha256:47667934874913a449b96faa7ef4777fa285d9ec29126ee80ed61c45b7cccf0e AS source
ENV GOWORK=off GOTOOLCHAIN=local
WORKDIR /src/services/api
COPY packages/go/go.mod /src/packages/go/go.mod
COPY services/api/go.mod services/api/go.sum ./
RUN go mod download
COPY packages/go /src/packages/go
COPY services/api ./

# docker build --target test; run it with MINDMESH_TEST_DATABASE_URL pointing at
# a disposable PostgreSQL (see README).
FROM source AS test
ENV CGO_ENABLED=1 MINDMESH_REQUIRE_POSTGRES=1
RUN go vet ./... && go test -run '^$' ./...
CMD ["go", "test", "-race", "-count=1", "./..."]

FROM source AS build
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mindmesh-api ./cmd/mindmesh-api

# Distroless static ships CA certificates and no shell.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS runtime
COPY --from=build /out/mindmesh-api /usr/local/bin/mindmesh-api
ENV MINDMESH_LISTEN_ADDR=:8080
EXPOSE 8080
USER 65532:65532
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=10s --timeout=5s --start-period=5s --retries=3 CMD ["/usr/local/bin/mindmesh-api", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/mindmesh-api"]
CMD ["serve"]
