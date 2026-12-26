# Go builds for the other kind of processor itself, without emulating it.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod *.go ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /moonfin-holyarrs .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /moonfin-holyarrs /
USER 65532:65532
EXPOSE 5055
ENTRYPOINT ["/moonfin-holyarrs"]
