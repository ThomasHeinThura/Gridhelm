FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY proto ./proto
COPY plugins ./plugins
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/gridhelm ./cmd/gridhelm-server ./cmd/gridhelm-agent
RUN mkdir -m 0700 -p /datasets/artifacts

FROM docker:28-cli@sha256:625d9431a9f54c5a2bc90f24f0e1c3d55b1349fd857dd85035f98c2c9acbdd4d AS docker-cli
FROM scratch AS local-worker
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=docker-cli /usr/local/bin/docker /usr/local/bin/
WORKDIR /etc/gridhelm
COPY --from=build /out/gridhelm-agent /usr/local/bin/
COPY agent.yaml ./
ENTRYPOINT ["/usr/local/bin/gridhelm-agent"]

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
WORKDIR /etc/gridhelm
COPY --from=build /out/ /usr/local/bin/
COPY --from=build --chown=65532:65532 /datasets /datasets
COPY server.yaml agent.yaml ./
USER 65532:65532
