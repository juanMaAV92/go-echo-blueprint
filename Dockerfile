# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/service .

# Without a shell nor a package manager: only the binary, the certificates and the time zones.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

COPY --from=builder /out/service /service
# Without ENVIRONMENT the service would think it is on the computer of a developer.
ENV ENVIRONMENT=prod
EXPOSE 8080
# As PID 1, so that it receives SIGTERM. "docker run <image> migrate" applies the migrations.
ENTRYPOINT ["/service"]
