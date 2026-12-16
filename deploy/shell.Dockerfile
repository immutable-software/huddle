# The huddle-shell image (IMM-3403, design docs/design/session-shell.md): the
# session shell's PTY server, cmd/huddle-shell, in an image whose only job is
# to be the source of the shell pod's init container. The shell pod runs the
# session's own image; the init container copies the static binary into a
# read-only emptyDir, and the shell container runs it from there:
#
#   initContainers:
#     - name: shell-server
#       image: <registry>/huddle-go-shell@sha256:...
#       command: ["/usr/local/bin/huddle-shell", "install", "/shell"]
#       volumeMounts: [{name: shell, mountPath: /shell}]
#   containers:
#     - command: ["/shell/huddle-shell"]
#       volumeMounts: [{name: shell, mountPath: /shell, readOnly: true}]
#
# The binary must run in any catalog image, glibc or musl, so it is static
# (CGO_ENABLED=0, checked below). Built by the build-shell step in
# .woodpecker.yml on every push to main, and locally from the repository root
# with:
#
#   docker build -f deploy/shell.Dockerfile -t huddle-shell .
#
# It bakes in no credentials: the per-pod token arrives as container env in
# the shell pod at launch.

FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/huddle-shell ./cmd/huddle-shell \
 && go version -m /out/huddle-shell | grep -q 'CGO_ENABLED=0'

FROM gcr.io/distroless/static-debian12:nonroot AS runtime
COPY --from=build /out/huddle-shell /usr/local/bin/huddle-shell
USER 10001:10001
# The image's default is the init container's job; the shell container runs
# the copy, /shell/huddle-shell, with no arguments.
ENTRYPOINT ["/usr/local/bin/huddle-shell"]
CMD ["install", "/shell"]
