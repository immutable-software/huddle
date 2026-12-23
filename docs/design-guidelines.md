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
a line; IMM-3357). The side menu is exactly the width the divider sets, at every window width (IMM-3496). The session
view's content is capped at that width and aligned to the LEFT, next to the side menu; a wider window leaves the extra
space empty on the right, kept for a future right column (see `docs/app-shell.md`, Home width).

## Settings pages: tables and forms (IMM-3390)

Every settings page (an organization's pages under `/orgs/{org}`, a project's under `/projects/{slug}`, `/settings`
and its Admin tabs) shows its lists and forms the same way, through three shared components in
`ui/src/lib/components/settings/`: `SettingsTable`, `SettingsForm` and `SettingsField`, with `SettingsAction` for a
button with its glyph.

### What the audit found (2026-12-15)

| area | pages | lists | forms |
|---|---|---|---|
| Organization | Access, Invitations, Providers, Projects (own markup); Integrations, MCP servers, Skills, Profiles, Permissions, Tokens, Workflows, Instructions (shared `Project*`/`Org*` components) | a `ul.rows` of separate cards (`orgSection.css`); Providers its own `.provider` cards; actions at the right; empty state a dim line | label above, `.field-note` help; one error line above the submit; submit alone at the bottom left with no Cancel; Email's buttons pinned at 44px and its Save an unstyled `<button>` |
| Project | General, Providers (`SchemaForm`/`ProjectSettings`), Network, Secrets, Integrations (Linear), MCP servers, Skills, Profiles, Permissions, Tokens, Images, Instructions, Sessions, Workflows | `ul.list` of `.row` cards with `.row-actions` (each component its own CSS); Sessions and Workflows a real `<table>` | label above; help under in some, as a placeholder in others; errors at the top or by the button; several fields still pinned at 44px |
| Settings and Admin | Preferences, Images, Directory, Install providers, Provider networks, Integrations, Floor grants, Activity, MCP servers, Skills, Profiles, Permissions, Tokens | cards like Project; Directory a sortable `<table>` (`aria-sort` header buttons) | as Project |

Everywhere: destructive buttons are `.button.danger`, a few behind `ConfirmDialog`; most buttons have no glyph.

### The rules

- **Lists.** The add action (`+`) sits above the list, at its left. A list of things is a `SettingsTable`: one bordered surface with hairline dividers, each row at least
  `--row-h` with the row padding, the thing's name first (`.name`, then `.mono` ids and a `.meta` line), and its
  actions at the right of the row. Below 520px the actions go under the text. Pass `columns` for real columns: it is
  then a `<table>`, and a column with a comparator sorts from its header button (`aria-sort` on the header).
- **Empty and error.** An empty list shows one dim line in place of the rows, saying what is missing and, where the
  caller can, what to do. A failed load replaces the rows with the error. A failed row action shows its error above
  the rows and takes focus.
- **Forms.** A form is a `SettingsForm` of `SettingsField`s: the label above the field, help text under it (never only
  a placeholder), and a field's error under that field. A refusal of the whole form sits above the button row and
  takes focus. Save, then Cancel (when there is something to cancel), sit at the bottom left; other actions (Send test
  email) follow them in the same row.
- **Destructive actions** are `.button.danger`. In a row they are the last action; in a form they sit in a separate
  block under a divider, apart from Save and Cancel. Deleting something that cannot be recovered asks first
  (`ConfirmDialog`).
- **Modals** (`ConfirmDialog`, `ModalDialog`) move their backdrop to the end of the body (`portal`) and close any open
  top-layer popover (`hideOpenPopovers`) when they open (IMM-3560), so they may be declared anywhere: inside a clipped
  header row a fixed backdrop is trapped in the row's stacking context and later content paints over it. A new modal
  does the same.
- **Glyphs.** Every action button has its glyph left of the label (`settingsGlyphs.ts`): `+` add, `✓` save, `✕`
  cancel, `✎` edit, `−` remove, revoke or delete, `↻` resend or retry, `✉` send, `↓` download, `⇄` replace a file, `⊕` connect, `⊖` disconnect, `⎘` paste, `↗` open. The label stays the accessible name.

### Where they are used

Moved so far: the organization's Roles and Access, Invitations, Email, Providers (the lists, Add, Back, and the
organization default's form, `OrgProviderDefault`) and Projects pages (IMM-3390); the shared Permissions
(`ProjectPermissionRules`, `DefaultPermissionMode`), Tokens (`ProjectTokens`, `TokenRotateAction`), Instructions
(`InstructionsEditor`), organization Integrations (`OrgIntegrations`, with the Linear and Volumes panels restyled but
behaving as before), organization Workflows (`OrgWorkflows`) and provider form (`ProviderForm`) components
(IMM-3394); and the Settings and Admin pages (IMM-3395): Organizations and Users, Images (list, add and edit forms, the
resource ceiling, the audit), Directory (a sortable `SettingsTable`; its expanded members are the table's `detail`
row), Install providers (default form and list), Provider networks, Integrations (with `SchemaForm` and the Volumes
panel), Protected namespaces and Activity; and the MCP servers, Skills and Profiles components (`ProjectMcpServers`,
`ProjectSkills`, `ProjectProfiles`) at every tier (IMM-3393), whose `DisclosureForm` takes a `glyph` (`add` by default). Options that came with them: `SettingsField` takes `raw` (the API's key, dim
after the label), `announce={false}` (the page's banner already announces the same refusal) and `errorTestId`, and
`SettingsAction` takes `pressed` for a toggle. The remaining pages, mostly the shared `Project*` components, move in the
follow-up issues listed on IMM-3390. `orgSection.css` no longer has the `.rows`/`.row`/`.main` card rules.
