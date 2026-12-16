> **Status (IMM-3411):** the `/lab/terminals` prototype, its CSP (`deploy/ui-lab-headers.conf`) and the ghostty-web and wterm dependencies were removed. The choice of terminal library and the session shell design live in `docs/design/session-shell.md`. This page is kept as the research record.

# Web terminals: research and prototypes (IMM-3398)

Research for the session shell (IMM-3396): which browser terminal library to build on. Checked 2026-12-15. The
prototypes are on the hidden page `/lab/terminals` (global Admin only), one tab per shortlisted library, each fed the
same scripted stream and a local echo line editor. No shell, no PTY, no session: everything runs in the browser tab.

Every claim below is marked **measured** (run here: npm registry, GitHub API, the built bundle, headless Chromium under
the app's real CSP) or **README** (taken from the project's own docs, not checked). Anything that needs a real phone is
marked **owner to try**.

## Recommendation

**xterm.js 6.0.0 with the WebGL renderer** (plus `addon-fit`, `addon-unicode11`, `addon-web-links`) for the session
shell, with ghostty-web kept on the lab page for the phone comparison.

This differs from the owner's lead (ghostty-web, IMM-3396 comment of 2026-12-15), for these reasons, all measured:

1. **It renders correctly under the app's CSP as it is.** It needs no `wasm-unsafe-eval`. Its WebGL renderer drew
   colours, true colour, box drawing and wide characters correctly in headless Chromium under the real policy. Its only
   CSP refusals are an injected `<style>` (`style-src-elem`) and a `style` attribute, which affect the scrollbar and the
   DOM renderer, not the WebGL canvas.
2. **ghostty-web is young and quiet.** The last stable release is 0.4.0 (2025-12-09); since then only `next`
   prereleases (last 2026-11-18). 11 commits since 2026-06-15, mostly CI; 95 open issues; 20 contributors. xterm.js
   had 100+ commits in the same window, 21k stars, and a 6.1.0 beta from 2026-11-27.
3. **ghostty-web has no touch or screen-reader code.** Its bundle has no `touchstart`, `touchmove`, `pointerdown`,
   `visualViewport`, `aria-live` or screen reader mode (a search of `dist/ghostty-web.js`); it draws to a canvas with a
   hidden textarea for input. xterm.js has touch handlers and a screen reader mode. The owner uses a phone.
4. **ghostty-web costs the most bytes and needs a CSP change.** About 1 MiB raw (300 KiB gzip), because its JS also
   carries a base64 copy of the WASM; and it needs `wasm-unsafe-eval`. Its own `init()` fetches a `data:` URL, which
   `connect-src 'self'` refuses, so the prototype loads the WASM as a same-origin build asset instead (`Ghostty.load`).

What would change this: if on the owner's phone ghostty-web is clearly better (keyboard, selection, scrolling), its VT
core (Ghostty's own parser) is the more complete one, and the CSP change it needs is small and already scoped to one
path here. wterm is the one to watch: newest (created 2026-04-14), very active, Apache-2.0, the only one that handles the
phone's `visualViewport`, but its DOM renderer breaks under our `style-src` (below), and it is labelled a Vercel Labs
experiment.

## Comparison

| | ghostty-web | xterm.js | wterm | hterm |
|---|---|---|---|---|
| npm package, pinned | `ghostty-web` 0.4.0 | `@xterm/xterm` 6.0.0 + addons | `@wterm/dom` 0.6.1 (+ `@wterm/core`) | none maintained |
| release date (measured) | 2025-12-09; `next` 2026-11-18 | 2025-12-22; beta 2026-11-27 | 2026-11-28 | `hterm-umdjs` 1.4.1, 2018-05-21 |
| licence (measured) | MIT | MIT | Apache-2.0 | BSD-3-Clause (libapps) |
| stars, commits since 2026-06-15 (measured) | 3.1k, 11 | 21.4k, 100+ | 3.7k, 100+ | mirror only |
| VT engine | Ghostty's parser in WASM (README) | JS parser, the de facto standard | Zig parser in WASM, ~49 KB (README); optional libghostty core | JS |
| renderer | canvas | WebGL2, DOM fallback | DOM; optional WebGL2 | DOM |
| WASM, so `wasm-unsafe-eval` | yes | no | yes | no |
| runs under the app's `style-src` (measured) | yes, no refusals of its own | WebGL yes; DOM renderer loses all colour | no: rows overlap, box drawing missing | not tried |
| lazy bytes, raw / gzip (measured) | 1036 / 303 KiB | 460 / 122 KiB | 221 / 76 KiB | n/a |
| touch code in the bundle (measured) | none | touchstart, touchmove, pointerdown | touchstart, pointerdown, visualViewport | n/a |
| screen reader | none in bundle (measured) | `screenReaderMode` option (README, code present) | DOM text, `announceOutput` (README, code present) | n/a |
| API | xterm.js-compatible (README; matched in the prototype) | `Terminal`, `open`, `write(data, cb)`, `onData`, addons | `new WTerm(el, opts)`, `init()`, `write`, `onData` option | `hterm.Terminal`, `io` |
| bracketed paste | yes (prototype enables `?2004`) | yes | yes | yes |

hterm is not prototyped: the only npm packages are unofficial repackagings last published in 2015-2018, and using it
means vendoring libapps by hand. Chromium's Secure Shell still uses it.

### Bundle sizes per library (measured)

From `pnpm build` and the Vite manifest (`docs/design/web-terminals-images/chunks.mjs`). Each is a dynamic import from
the lab page only; every other page's static bundle is byte-identical to origin/main's (only the route table,
`app.js`, grew by 280 bytes).

| library | chunks | raw | gzip |
|---|---|---|---|
| ghostty-web | JS 623.4 KiB (includes a base64 copy of the WASM) + `ghostty-vt.wasm` 413.1 KiB | 1036.5 KiB | 303.4 KiB |
| xterm.js | core 321.6 + webgl 107.6 + unicode11 23.6 + web-links 2.3 + fit 1.2 + CSS 3.5 KiB | 459.8 KiB | 121.5 KiB |
| wterm | dom and core 158.9 KiB + `wterm.wasm` 53.8 KiB + CSS 8.6 KiB | 221.3 KiB | 75.5 KiB |
| the lab page itself | node chunk | 13.9 KiB | 6.1 KiB |

wterm also emits a 71.8 KiB `wasm-inline` chunk (the WASM as base64) that is never loaded, because the prototype passes
`wasmUrl`.

### Behaviour in headless Chromium under the real CSP (measured)

Chromium 159 headless shell, software WebGL (SwiftShader), in a pod with only the DejaVu fonts, so CJK and emoji
render as boxes for every library (a font gap, not a library one). The page was served with the header files exactly
as nginx sends them (script hashes filled): `docs/design/web-terminals-images/labserve.mjs`, driven by `lab.mjs` and
`probe.mjs` there.

| case | mounts | CSP refusals of its own | 50k-line burst (3.7 MB) | TUI redraw, 120 frames |
|---|---|---|---|---|
| ghostty-web, canvas | yes | none | 1589 ms, 2.3 MB/s | 19 fps |
| xterm.js, WebGL | yes | `style-src-elem`, `style-src-attr` | 1499 ms, 2.5 MB/s | 13 fps |
| xterm.js, DOM | yes | the same; no cell has a colour | 703 ms, 5.3 MB/s (styles refused, so not comparable) | 50 fps |
| wterm, DOM | yes | `style-src-attr`; rows overlap | 1323 ms, 2.8 MB/s | 30 fps |
| wterm, WebGL | yes | `style-src-attr` | 2162 ms, 1.7 MB/s | 16 fps |

The app itself raises one `style-src-attr` refusal on every page measured (`/` and `/account/appearance`, from a shared app chunk); it is not counted above. The
throughput figures come from one run on software WebGL in a shared pod: read them as relative, and expect a real
GPU to change the WebGL rows most. Burst time is from the first write to two frames after the library has parsed the
last chunk (xterm.js and ghostty-web call back when parsed; wterm parses synchronously).

What the screenshots show (`docs/design/web-terminals-images/`):

- `xterm-webgl.jpg`: colour, the true-colour ramps, box drawing and block elements all correct, the `|` column aligned.
- `ghostty-web.jpg`: colours and ramps correct, but every cell is too wide (letter spaced) and box drawing has gaps.
  This may be its font measurement with the fonts in this pod: **owner to try** on a real browser.
- `wterm-dom.jpg`: colours partly survive (those set through the CSSOM), but rows overlap and box drawing is mostly
  missing, because its renderer writes `style="..."` attributes in HTML, which `style-src` without `'unsafe-inline'`
  refuses.

Typing through each library's own input reached the echo editor for all but wterm with WebGL, where the headless
click did not focus its input (unverified whether that holds in a real browser).

## CSP

The app's policy (`deploy/ui-security-headers.conf`, `docs/ui-csp.md`) refuses WebAssembly compilation. ghostty-web and
wterm need `'wasm-unsafe-eval'` in `script-src`, which allows compiling WebAssembly only, not `eval()` or
`new Function()`. The UI is a static SPA served by nginx, so there is no server-side route gate; the narrowest change the
setup allows is a header per path:

- `deploy/ui-lab-headers.conf` is the app's policy with `'wasm-unsafe-eval'` added and nothing else (pinned by
  `TestUILabCSP` in `ui_csp_test.go`).
- `deploy/ui-nginx.conf` sends it from one exact-match location, `location = /lab/terminals`, and nowhere else.
- In an SPA the policy is the one the document was loaded with, so the page makes every in-app navigation away from it
  a full load (`beforeNavigate`), and the rest of the app always runs under the stricter policy. Arriving at the page
  by an in-app link would keep the strict policy; the page then says WebAssembly is refused and offers a full load.

`style-src` is not loosened. For the shell feature, xterm.js's WebGL renderer needs nothing; the scrollbar styling it
injects is refused, which costs a styled scrollbar only (the xterm.js CSS file still applies).

## The prototype page

- Path: `/lab/terminals`, in no menu. `ui/src/routes/lab/terminals/+page.svelte`.
- Gate: the same as the Settings page, `isGlobalAdmin(getMe())` in the client. Others see "You do not have access to
  this page." and no library is loaded. The UI is a static SPA, so the server sends `index.html` to anyone (as for every
  route); the page holds no data and calls no API but `/api/v1/me`, so it exposes nothing.
- Libraries: `ui/src/lib/lab/terminals.ts`, one dynamic import each. Script and echo editor:
  `ui/src/lib/lab/terminalScript.ts`.
- Each tab renders: the 16 ANSI colours and attributes (bold, dim, italic, underline, curly underline, inverse,
  strike), the 256-colour cube, 24-bit ramps, Unicode (Latin, CJK, Hangul, emoji with ZWJ and skin tone, combining
  marks, Arabic, symbols, Powerline), box drawing, block and braille characters. Buttons run a full-screen TUI redraw on
  the alternate screen (fps shown) and a 50k-line burst (time and MB/s shown). The echo editor turns on bracketed paste
  and reports pastes, shows control keys and escape sequences as text, and a key bar sends Esc, Tab, Ctrl-C and arrows.
  xterm.js and wterm have a renderer select.

## Owner to try on a phone

Open `/lab/terminals` on the dev server, by its address, and for each tab:

1. Tap the terminal: does the soft keyboard open, and does the terminal stay visible above it (or scroll under it)?
2. Type a word and Enter: the echo should say `you typed: ... (N chars)`. Try autocorrect, swipe typing and a word
   suggestion: do they arrive once, whole?
3. Esc and Ctrl: the phone keyboard has neither; use the key bar and check the status line shows `<Esc>` and `^C`.
   Does an external keyboard's Ctrl-C reach it?
4. Paste: long-press, Paste. The echo should say `[bracketed paste, N chars]`.
5. Select and copy: long-press on output text. Can you select a range and copy it? (Canvas renderers, ghostty-web and
   xterm.js WebGL, may not offer the native selection handles.)
6. Scroll back after the 50k-line burst with a finger, and pinch: does it scroll smoothly, and does pinch zoom the page
   or the text?
7. Rotate the phone: does it refit?

Also on a desktop: whether ghostty-web's letter spacing and box drawing are right with real fonts (they were not in
the headless run), and the screen reader (VoiceOver) on xterm.js, which needs `screenReaderMode: true` (not switched on
in the prototype).

## Full products, for architecture (README)

- **ttyd** (MIT, C): libwebsockets server running a command on a PTY per connection, xterm.js client; binary frames
  with a one-byte type prefix (input, resize, pause/resume flow control).
- **gotty** (MIT, Go; the maintained fork is sorenisanerd/gotty): the same shape, xterm.js client, WebSocket with a
  type byte, optional permit-write and a TLS client certificate.
- **sshx** (MIT, Rust): a collaborative terminal; a local agent streams to a server that relays to browsers, end-to-end
  encrypted, xterm.js per pane on an infinite canvas.
- **Coder** (AGPL, Go): its web terminal is xterm.js over a WebSocket to a reconnecting PTY in the workspace agent,
  keyed by a client-chosen id, so a reload reattaches to the same PTY with recent output replayed. ghostty-web is also
  Coder's project (`coder/ghostty-web`).

The common pattern for IMM-3396: xterm.js in the browser, one WebSocket per terminal carrying input, output and resize,
flow control so a fast producer cannot swamp the browser, and a reconnect id so a dropped phone connection reattaches.
