# Design guidelines: density, glyphs and chrome (IMM-3352)

The owner's standing rules for the UI (2026-12-14). Any new or changed screen follows them. Colour tokens and contrast
are in [theme.md](theme.md); this page covers size, spacing, glyphs and page chrome.

## Text: the session stream's size and face

UI text is the same size and typeface as the message text in the session stream. Do not pick a font size per
component: use `--text-ui` (or inherit it from `body`, which sets it).

| token | value | matches |
|---|---|---|
| `--text-ui` | `var(--text-s)`, 0.85rem (about 14px); 1rem on a phone (640px and under) | `.stream` sets `--text-s`; its `.prose` is 1rem on a phone and now reads `--text-ui` |
| `--font-ui` | `var(--font-body)` | the stream sets no face of its own, so it shows the body face |

The phone size is 1rem because the stream's prose is 1rem there, and because iOS zooms into a focused field whose
text is under 16px. Smaller secondary text (a timestamp, a count) may use `--text-s` or `0.8em`, never a second
hard-coded rem size for ordinary text.

## Compact controls and rows

Buttons, text fields and selects are compact: about two thirds of the old 38-44px. List rows (a file, a menu item, a
filter option) are as tight.

| token | value | use |
|---|---|---|
| `--control-h` | 1.75rem (28px); 2.25rem (36px) on a touch screen | `min-height` of a button, a one-line field, a select, an icon button |
| `--control-pad-y`, `--control-pad-x` | 0.2rem, 0.6rem | a button's and a field's padding |
| `--row-h` | 2rem (32px); 2.25rem (36px) on a touch screen | `min-height` of a list row or menu item |
| `--row-pad-y`, `--row-pad-x` | 0.2rem, 0.5rem | a row's or menu item's padding |

The tokens live in their own `html { }` block in `ui/src/app.css`, not in the `:root` palette block, because the
touch and phone rules set them again and the palette declares each token once (`theme.test.ts`).

Where they apply today:

- `.button` (global, `app.css`): `--control-h` high with the control padding; an `inline-flex` box, so a glyph and its
  label centre together.
- Text fields and selects (global `:where(input, select, textarea)`): the control padding, `--text-ui`, and
  `--control-h` for one-line fields and selects.
- Component `.button` rules that used to pin `min-height: 44px` now use `--control-h` (phone-only media rules in the
  session components keep `--touch`).
- The Files page (`ProjectFiles.svelte`): rows, breadcrumbs, menus, the toolbar and dialog buttons.
- The Home side menu header (`SessionsPaneHeader.svelte`): the search field, the icon buttons and the view menu.

Component text fields that still pin `min-height: 44px` (for example in the MCP server and network settings) are
left as they were; move them to `--control-h` when the component is next changed.

### Touch targets: the trade-off

A compact control is smaller than the 44px of `--touch` (WCAG 2.5.5 AAA, Apple HIG). On a touch screen
(`@media (pointer: coarse)`) `--control-h` and `--row-h` rise to 36px: above the 24px of WCAG 2.5.8 (AA), below 44px.
That is the owner's choice: a denser screen at the cost of a slightly smaller target. Keep `--touch` (44px) where a
miss is costly or the target is the only way out: the phone bar and its close button (`AppShell`), the shell footer,
and the session components' own phone rules. Leave room between neighbouring targets (`gap` of at least 0.25rem) so
a 36px target does not border another.

## Glyphs on toolbar buttons

Every toolbar button has a glyph to the left of its text. On a phone the text may hide and the glyph alone carries
the meaning, so the glyph must say what the button does; keep the text as the accessible name (a visually hidden
label or `aria-label` when the text is hidden).

## "Add" actions

An action that adds something uses the same "+" glyph as the top of the side menu (the `+ New` button,
`NewMenu.svelte`). When there is more than one thing to add, the "+" button opens a popup menu of the choices
rather than showing a row of separate add buttons.

## Home has no chrome; standalone pages keep theirs

Home is the `/` route. A view inside it (the session view, a run, the Files tab and the other panes Home shows) has
no breadcrumbs, no page heading and no intro text: the side menu already says where you are. A standalone page (a
settings page, an admin page, anything reached outside Home) keeps its breadcrumbs, heading and intro.

## The session view's width

On a desktop the session view has a maximum width, `--session-max-width` (50rem, about 100 characters of stream text
a line; IMM-3357). A wider window gives the extra width to the side menu, not to the session view.
