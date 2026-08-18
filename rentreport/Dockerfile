ARG BUILD_FROM
ARG GO_IMAGE=golang:1.26-alpine

# ---------------------------------------------------------------------------
# Build stage: produce a fully static binary (CGO disabled) so the runtime
# image needs nothing but CA certificates.
# ---------------------------------------------------------------------------
FROM ${GO_IMAGE} AS builder

ARG BUILD_VERSION=dev

WORKDIR /build

COPY src/go.* ./
RUN go mod download

COPY src/ ./
RUN CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${BUILD_VERSION}" \
    -o /out/rentreport ./cmd/rentreport

# ---------------------------------------------------------------------------
# Runtime stage
# ---------------------------------------------------------------------------
FROM ${BUILD_FROM}

RUN apk add --no-cache ca-certificates

COPY --from=builder /out/rentreport /usr/bin/rentreport

LABEL \
    io.hass.name="RentReport" \
    io.hass.description="Receive rent receipts on Telegram, archive them in Google Drive and forward them over WhatsApp" \
    io.hass.type="addon" \
    io.hass.arch="aarch64"

CMD ["/usr/bin/rentreport"]
