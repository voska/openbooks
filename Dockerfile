# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
WORKDIR /src

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /out/books ./cmd/books

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/books /usr/local/bin/books
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/books"]
CMD ["serve", "--bind", "0.0.0.0:8080"]
