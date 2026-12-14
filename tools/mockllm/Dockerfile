# mockllm — deterministic mock model provider for the AI-gateway e2e. Stdlib
# only, so the build is a plain `go build`; distroless like the gateway.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY tools/mockllm/ .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /mockllm .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /mockllm /mockllm
EXPOSE 8089
ENTRYPOINT ["/mockllm"]
