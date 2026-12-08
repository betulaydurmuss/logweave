FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/logweave ./cmd/logweave

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/logweave /usr/local/bin/logweave
USER nonroot:nonroot
EXPOSE 8752
ENTRYPOINT ["/usr/local/bin/logweave"]
CMD ["serve", "-demo", "-addr", "0.0.0.0:8752", "-listen-any"]
