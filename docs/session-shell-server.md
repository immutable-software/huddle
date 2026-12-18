# The session shell PTY server (IMM-3403)

`cmd/huddle-shell` is the server inside a session shell pod (epic IMM-3396, design `docs/design/session-shell.md`, sections 1 and 2). The API reaches it by pod IP with a per-pod bearer token, as it reaches the per-volume files brokers, and relays it to the browser's terminal. This page is the server's contract; the package comment of `cmd/huddle-shell/server.go` holds the same protocol and the tests pin it.

## The image and the copy

`deploy/shell.Dockerfile` builds a static binary (`CGO_ENABLED=0`, checked in the build stage) into a distroless image, `huddle-go-shell`, whose default command is `huddle-shell install /shell`. The shell pod runs the **session's own image**; an init container `shell-server` from `huddle-go-shell` by digest runs that default and copies the binary into a read-only `emptyDir` mounted at `/shell`, and the shell container's command is `/shell/huddle-shell`. The copy is the binary's own `install` subcommand (a temporary file, mode 0555, then a rename), so the image needs no `cp` or shell. Woodpecker's `build-shell` step pushes it on every main push and records `.shell-image-digest`; `publish-charts` bakes it into the chart value `sessionShell.image` (IMM-3425).

## Configuration

| variable | default | meaning |
|---|---|---|
| `HUDDLE_SHELL_TOKEN` | required | at least 32 bytes after trimming; the bearer token |
| `HUDDLE_SHELL_ADDR` | `:7681` | listen address |
| `HUDDLE_SHELL_DIR` | the process's cwd | the shell's working directory |
| `HUDDLE_SHELL_IDLE` | `10m` (also the maximum) | exit after this long with no client attached |
| `HUDDLE_SHELL_MAX_AGE` | `8h` (also the maximum) | exit this long after start |
| `HUDDLE_SHELL_LOG_LEVEL` | `info` | slog level |

Every `HUDDLE_SHELL_*` variable is removed from the shell's environment; everything else (project secrets, `HOME`, session ids) passes through, and `TERM=xterm-256color` is added when unset. The server marks itself non-dumpable (`PR_SET_DUMPABLE 0`), so the shell, running as the same uid, cannot read the token from `/proc/<pid>/environ`. As the container's PID 1 it reaps every orphan the shell leaves.

The shell is `bash -l` when the image has bash, else `sh -l`, started at the first attach in a new session (its own process group) at 80x24.

## Protocol

- `GET /healthz`: 200 `ok`, no auth (the readiness probe).
- `GET /shell`: a WebSocket upgrade with `Authorization: Bearer <token>`, compared in constant time over SHA-256 digests. 401 without a valid token, before the upgrade; 410 once the server is ending.
- **One client at a time.** A new attach displaces the current one, which gets the closed status with reason `displaced`.

Frames:

| direction | frame | content |
|---|---|---|
| client to server | binary | terminal input, at most 64 KiB per frame (a larger one closes with 1009) |
| client to server | text | `{"type":"resize","cols":N,"rows":N}` (1 to 1000 each; others ignored), `{"type":"pause"}`, `{"type":"resume"}`, `{"type":"ping"}`; unknown types ignored, malformed JSON closes with 1003 |
| server to client | text | `{"type":"status","state":"ready"}` first, then the replay |
| server to client | binary | terminal output, at most 32 KiB per frame; first the replay of up to 256 KiB of recent output |
| server to client | text | `{"type":"pong"}` |
| server to client | text | last: `{"type":"status","state":"closed","reason":R}`, with `"code":N` (the shell's exit status) when R is `exited` |

Closed reasons: `exited`, `displaced`, `idle`, `max_age`, `terminated` (SIGTERM), `keepalive`, `write_timeout`, `start_failed`.

## Limits and flow control

- **Keepalive:** a WebSocket ping every 25 seconds; two missed pongs drop the client.
- **Backpressure:** one goroutine reads the PTY. It always feeds the replay ring, and with a client attached it hands each chunk to a queue of four 32 KiB chunks and blocks while the queue is full, so the PTY is read only as fast as the socket drains. `pause` stops the reader entirely until `resume`, a new attach or the end. With no client attached it reads into the ring only. Output is capped at 4 MiB/s.
- **Idle:** 10 minutes with no client attached (from start, and from each detach). **Maximum age:** 8 hours from start. Either sends SIGHUP to the shell's process group, SIGKILL 5 seconds later, and the server exits. Both can be lowered by the environment, never raised.
- **Exit:** when the shell exits the server drains its output (up to 2 seconds), sends `exited` with the code, kills what is left of the process group and exits 0.

## Logging

Events only: `listening`, `attach`, `detach` (reason and total byte counts), `resize` (debug), `refused` (remote address) and `exit`. Terminal input and output and the token never reach the log at any level; `TestNoTerminalBytesInLogs` pins it.

## Is the feature on? (IMM-3489)

`GET /api/v1/me` carries `session_shell_enabled` (true only when the server built a shell pod manager, that is `sessionShell.enabled`; omitted when off). The route itself answers 404 "session shells are not enabled on this server" when off. The UI reads the flag to hide the Shell button and the `tab=shell` panel.
