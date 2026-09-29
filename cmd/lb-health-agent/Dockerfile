# The agent is deliberately dependency-free: `go mod init` inside the builder keeps
# the image independent of the test module's (very large) dependency graph.
FROM golang:1.26-alpine AS builder
WORKDIR /build
COPY *.go .
RUN go mod init lb-health-agent && \
    go mod edit -go=1.26 && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o lb-health-agent .

FROM scratch
COPY --from=builder /build/lb-health-agent /lb-health-agent
ENTRYPOINT ["/lb-health-agent"]
