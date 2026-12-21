# Build on the runner's own platform and let Go cross-compile, as the other
# backends do.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder
ARG TARGETOS TARGETARCH
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /proxmox-backend ./cmd/

FROM alpine:3.24.3
RUN apk --no-cache add ca-certificates
COPY --from=builder /proxmox-backend /usr/local/bin/proxmox-backend
USER 65534:65534
ENTRYPOINT ["proxmox-backend"]
