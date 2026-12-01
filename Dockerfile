# Build stage. Pinned to a minor version so a rebuild six months from now
# produces the same binary rather than a surprise.
FROM golang:1.23-alpine AS build

WORKDIR /src

# Dependency layer first: this module has none, but keeping the step means
# the cache still works the day one is added.
COPY go.mod ./
RUN go mod download

COPY . .

ARG VERSION=dev
# CGO off and a static binary, which is what lets the final image be
# distroless. -trimpath keeps build paths out of the artifact.
RUN CGO_ENABLED=0 GOOS=linux go build \
      -trimpath \
      -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/chainwatch ./cmd/chainwatch

# Test stage, built only when asked for: docker build --target test .
FROM build AS test
RUN go vet ./... && go test ./...

# Runtime stage. distroless/static carries CA certificates, which the
# explorers need over TLS, and nothing else: no shell, no package manager.
FROM gcr.io/distroless/static-debian12:nonroot AS runtime

COPY --from=build /out/chainwatch /usr/local/bin/chainwatch

USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/chainwatch"]
CMD ["-help"]
