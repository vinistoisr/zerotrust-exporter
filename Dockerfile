# Built on the machine's own platform and cross-compiled, which is much faster
# than emulating each target.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /zerotrust-exporter .

# No shell or package manager, and not root.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /zerotrust-exporter /zerotrust-exporter
EXPOSE 9184
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/zerotrust-exporter", "healthcheck"]
ENTRYPOINT ["/zerotrust-exporter"]
