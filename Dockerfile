# syntax=docker/dockerfile:1

# Build on the platform of the builder and cross-compile, so that a build for arm64 or arm/v6 does not run under
# emulation. The application is pure Go (BlueZ is reached over D-Bus), so the binary is static.
# The alpine variant is used because the Debian one has no linux/arm/v6 image, in case the build runs on such a host.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build

ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .

# TARGETVARIANT is "v6" for linux/arm/v6 and empty for the other platforms, GOARM ignores it there.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w" -o /out/watch-power-bt .

# The image runs as root on purpose. A JK BMS and the BLE inverter are reached through BlueZ on the host, over the
# D-Bus system bus, and BlueZ only lets root and the users of the host's "bluetooth" group talk to it. A user of the
# image does not exist on the host, so it would be refused. A setup that only reads Solarman data loggers does not
# need Bluetooth, and can run as another user, see the README.
#
# Alpine has an image for linux/arm/v6, distroless has not. It brings a shell for docker exec and the CA certificates.
# The stage has no RUN, so building it for another platform does not need emulation.
FROM alpine:3

COPY --from=build /out/watch-power-bt /usr/local/bin/watch-power-bt

# The configuration file is mounted here, see the Docker section of the README for how to run the image.
WORKDIR /etc/watch-power

EXPOSE 9100

ENTRYPOINT ["/usr/local/bin/watch-power-bt"]
CMD ["prom", "--config", "/etc/watch-power/watch-power.yml"]
