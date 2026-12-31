# Session status when sub-agents are working (IMM-3734 design)

Status: proposal, nothing built. Mockup: `docs/design/subagent-status-mockups/index.html` (`?m=desk` or `?m=phone`, `&t=dark`); shots `desktop-light.png`, `desktop-dark.png`, `phones-light.png`, `phones-dark.png` in the same folder.

## Problem

A session whose own agent is idle but whose sub-agents are working reads differently in two places (owner, 2026-12-31, screenshot of Settings > Activity):

- **Side list and header** (IMM-3683, IMM-3711): the animated working H with a small count badge. The parent's own state is not visible.
- **Settings > Activity > Agent pods** (`AdminPods.svelte`): a plain gray ring, because the pod's state is `idle`. Nothing says sub-agents are working.

Two further mismatches found while reviewing:

- Activity draws an idle pod as the **Asleep** ring (`--pip-asleep`), while the side list draws an idle session that holds a pod as the **Ready** solid teal dot (`--pip-ready`). A held pod is Ready everywhere, so the ring on Activity is wrong on its own, before sub-agents come into it.
- Activity's pip is `aria-hidden`; the side list and header pips carry `role="img"` and a label. The state text beside the pip is the only label on Activity.

## Current language (pips are 0.6rem, about 10px)

| State | Pip | Token |
|---|---|---|
| Working, Starting | animated H, no fill | `--tone-green` (text tone) |
| Idle | gray dot | `--pip-idle` |
| Unread | blue dot | `--pip-unread` |
| Needs input | orange dot | `--pip-needs-input` |
| Failed, Interrupted | red dot | `--pip-failed` |
| Ready (idle, pod held) | teal dot | `--pip-ready` |
| Asleep (idle, no pod) | hollow ring | `--pip-asleep` |
| Sub-agents working (IMM-3683/3711) | H plus a count badge, no layout space; a waiting sub-agent shows the needs-input pip and wins | badge `--ink-dim` |

## Rules for every option

1. One component renders the pip: the same markup and CSS on the side list, the header and Activity (today three copies). The pip takes the session's own state and a count of working sub-agents (the session itself excluded).
2. The accessible name always says both, in words: `Idle, 3 sub-agents working`, `Needs input (a sub-agent)`. Colour and motion are never the only signal.
3. A sub-agent that needs a person wins (orange, as in IMM-3683); it is a call to act, so it hides the working signal.
4. The pip keeps its footprint (no row shift) except where an option says otherwise.
5. Activity's state text says it too: `Idle, 3 sub-agents working` in place of `Idle 1m`.
6. Reduced motion: the animations stop and the shape alone carries the meaning (the count stays).

## Options

All three show: working, idle with 1 and with 3 working sub-agents, a sub-agent needing input, Ready, Asleep, in light and dark, desktop and phone. A plain Idle session with a held pod is Ready, so the two share a row.

**A. Keep the H, add a count (today, made consistent).** Working H plus badge on every surface. Cheapest and already built for two surfaces. But a session that is itself idle looks the same as one that is working; only the badge and the text differ, so "the parent is idle" is lost, which is what confused the owner. Activity would change from a ring to the H.

**B. Own pip plus satellite dots.** The pip keeps the parent's state (Ready teal, Asleep ring). One 5px pulsing green dot per working sub-agent sits beside it, up to 3, then `+N`. Reads literally ("one dot, one sub-agent") and the parent's state stays clear. Costs about 18px of row width, which shifts the title, and the three dots at 5px are hard to tell apart from each other on a phone. Two ideas in one glyph (state dot, then a separate dot group) is the busiest of the three.

**C. Own pip inside a working halo.** The pip keeps the parent's state; a slowly turning dashed green ring around it says "sub-agents are working now", with the count on the ring. Same footprint as today (the ring overflows like the H does), one extra element, the parent's state readable inside it, and it reads as "this thing, with activity around it". Weakness: the dashed ring at 16px is fine detail, so the count and the label do the real work on a phone, and an idle gray ring inside a dashed ring (Asleep) is the hardest case to read at size.

## Recommendation: C

It answers the owner's question directly: the pip says what the session itself is doing, and the halo plus count says sub-agents are working. It adds no width, it is one rule for all three surfaces, and it keeps the H for the case it means (this agent is working). The 3x zoom row in the mockup shows each option at readable size; at 1x C's weakness is the thin ring, handled by the count (always shown) and the label. If the ring proves too fine in the first build, fall back to A, whose badge is already proven at this size; B is not recommended because of the layout shift.

## If built

- A small shared `SessionPip.svelte` (own state, working-sub-agent count, pod) used by `SessionsList.svelte`, `SessionTitle.svelte` and `AdminPods.svelte`; the three local `.pip` rule sets are removed. A new `--pip-sub` token (green, light and dark, contrast checked in `theme.test.ts` like the others).
- Activity needs the count per pod: the Admin pods read adds `workingSubAgents` per session (the same count the list uses), and its idle pip uses Ready teal, not the Asleep ring.
- Open for the owner: whether Starting keeps the H (yes, proposed), and whether the halo shows for a sub-agent that is queued rather than running (proposed: no, running only, as today).
