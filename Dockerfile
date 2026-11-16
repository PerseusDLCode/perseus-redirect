# perseus-redirect: one static Go binary (standard library only) on a
# distroless base, so there is no shell, package manager or libc to patch.
# The spreadsheet mapping is compiled into the binary; the only state is the
# last good MVP manifest, cached under /var/lib/perseus-redirect.

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY . .
RUN go vet ./... && go test ./... \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/perseus-redirect . \
 && mkdir -p /out/state

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/perseus-redirect /perseus-redirect
# Owned by nonroot so a fresh named volume mounted here is writable.
COPY --from=build --chown=65532:65532 /out/state /var/lib/perseus-redirect
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/perseus-redirect"]
CMD ["serve"]
