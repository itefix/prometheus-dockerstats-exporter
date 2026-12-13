FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build

ARG TARGETOS TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY go.mod *.go docker-stats-exporter.conf ./
RUN go test ./...
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/docker-stats-exporter .

FROM scratch

WORKDIR /opt/docker-stats-exporter

COPY --from=build /out/docker-stats-exporter ./
COPY docker-stats-exporter.conf ./

EXPOSE 9417

ENTRYPOINT ["/opt/docker-stats-exporter/docker-stats-exporter"]
