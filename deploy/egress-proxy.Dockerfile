# The huddle-egress-proxy image: the provider egress proxy served by
# cmd/huddle-egress-proxy. Built by the build-egress-proxy step in
# .woodpecker.yml on every push to main, and locally from the repository root with:
#
#   docker build -f deploy/egress-proxy.Dockerfile -t huddle-egress-proxy .
#
# Stage 1 compiles a static binary; stage 2 is distroless with no shell, run
# as uid 10001 (gid 10001), a number rather than a name, so the pod's
# securityContext can prove non-root without the image's user database. It
# bakes in no credentials: HUDDLE_EGRESS_PROXY_KEY arrives as container env at
# launch.

FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/huddle-egress-proxy ./cmd/huddle-egress-proxy

FROM gcr.io/distroless/static-debian12:nonroot AS runtime
COPY --from=build /out/huddle-egress-proxy /usr/local/bin/huddle-egress-proxy
USER 10001:10001
# The default HUDDLE_EGRESS_PROXY_ADDR is :3128; set it to listen elsewhere.
EXPOSE 3128
ENTRYPOINT ["/usr/local/bin/huddle-egress-proxy"]
