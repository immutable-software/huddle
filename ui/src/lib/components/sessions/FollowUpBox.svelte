<script lang="ts">
	import type { SessionController } from './sessionController.svelte';
	import Composer from './Composer.svelte';
	import ChangeModel from './ChangeModel.svelte';
	import ChangeImage from './ChangeImage.svelte';
	import ModalDialog from './ModalDialog.svelte';
	import { enterToSend } from './enterToSend';
	import StatusRow from './StatusRow.svelte';
	import StopTurn from './StopTurn.svelte';
	import WaitingBar from './WaitingBar.svelte';
	import AllowAll from './AllowAll.svelte';
	import { heldPermissions } from '$lib/agentEvent';
	import { pendingToAllow } from '$lib/allowAll';
	import type { Snippet } from 'svelte';
	import RestartSession from './RestartSession.svelte';
	import type { ParticipantsController } from './participants.svelte';
	import { userDirectory } from '$lib/userDirectory.svelte';
	import PermissionModeControl from './PermissionModeControl.svelte';
	import { hasRunStatus } from '$lib/projectSessions';
	import { tick } from 'svelte';
	import { sessionImage, imageLinkLabel, runningAgents, cannotRunModel, composerState, contextPercent, composerPlaceholder, notSentNote, reopenable, launchChangeable, restarted, RESTARTED_NOTE, restartable, runningTurnID, type Conv } from './sessionState';

	/**
	 * The comms area under an open session's stream (IMM-2399): one line (IMM-2586) of status text and Stop on the
	 * left and the icons (Auto, context, filters, agents) on the right, the waiting bar when something waits, and the
	 * one-line composer. At rest that is two lines.
	 */
	let {
		ctrl,
		s,
		filtersOpen = false,
		filtersFailed = false,
		onfilters,
		agentsOpen = false,
		onagents,
		contextOpen = false,
		oncontext,
		height = $bindable(0),
		people,
		meID,
		goal,
		parentTitle = '',
		compact = false
	}: {
		/**
		 * A phone (IMM-3104): the status row folds into the composer. Stop takes Send's place while a turn runs and the field is empty with nothing attached (with text or a file, Send stays so a message can queue), the context
		 * fill is a ring on that button, and the model, image, goal, permission mode, filters and context are in the options panel.
		 */
		compact?: boolean;
		ctrl: SessionController;
		s: Conv;
		/** Whether the filter dialog is open. */
		filtersOpen?: boolean;
		/** The display settings could not be read. */
		filtersFailed?: boolean;
		/** Opens the filter dialog from the status row's glyph. */
		onfilters?: (opener: HTMLElement) => void;
		/** Whether the agents dialog is open (IMM-2491). */
		agentsOpen?: boolean;
		/** Opens the agents dialog from the status row's count (IMM-2491). */
		onagents?: (opener: HTMLElement) => void;
		/** Whether the context dialog is open (IMM-2491). */
		contextOpen?: boolean;
		/** Opens the context dialog from the status row's indicator (IMM-2491). */
		oncontext?: (opener: HTMLElement) => void;
		/** The sticky area's measured height in px (IMM-2491), so the jump button floats just above it; 0 until measured. */
		height?: number;
		/** The session's people (IMM-2608): the @ in the field suggests them and the project's other members. Left out, no suggestions. */
		people?: ParticipantsController;
		meID?: string;
		/** The session goal's button (IMM-3068), passed on to the status row. */
		goal?: Snippet;
		/** The title of the session this one is a sub-agent of (IMM-3101), for the note a sub-agent shows in place of the box. */
		parentTitle?: string;
	} = $props();

	const nameOf = (id: string) => {
		const u = userDirectory.user(id);
		return u?.name.trim() || u?.email?.split('@')[0]?.trim() || undefined;
	};
	// Stop shows only while a turn runs (IMM-2578). The status words moved to the stream's end (IMM-2854).
	const turnRunning = $derived(runningTurnID(s) !== '');
	const candidates = $derived(people?.mentionCandidates(meID, nameOf));
	$effect(() => {
		ctrl.mentionNames = (candidates ?? []).map((c) => c.name);
	});
	$effect(() => {
		if (people) userDirectory.want([...people.participants.map((p) => p.user_id), ...people.members]);
	});

	// IMM-3353: a participant who may not run the model is told before sending that the agent will not get it.
	const chatOnly = $derived(cannotRunModel(s.session, meID));
	$effect(() => {
		if (chatOnly) userDirectory.want([s.session.created_by]);
	});
	const fill = $derived(s.session.context);
	const percent = $derived(fill ? contextPercent(fill.used_tokens, fill.window_tokens) : null);
	const composerWord = $derived(composerState(s, ctrl.stopping));
	const changeable = $derived(s.session.status !== 'failed' && launchChangeable(s));
	const composerShown = $derived(!(s.session.status === 'failed' || s.session.single_reply || reopenable(s)));
	// IMM-3360, phone and desktop alike: the context ring, image and model sit beside the field and the details panel is the chevron's.
	const rowShown = $derived(composerShown);
	let toolsOpen = $state(false);
	let detailsOpen = $state(false);
	let chevron: HTMLButtonElement | undefined = $state();
	const uid = $props.id();
	const detailsId = `${uid}-details`;
	// IMM-3377: the panel's model and image open a dialog each. A subscription session's model is its owner's to change (IMM-3355).
	const modelEditable = $derived(changeable && (!s.session.subscription_id || (!!meID && s.session.created_by === meID)));
	let modelOpen = $state(false);
	let imageOpen = $state(false);
	let modelButton: HTMLButtonElement | undefined = $state();
	let imageButton: HTMLButtonElement | undefined = $state();
	const imageFull = $derived(sessionImage(s.session, (id) => ctrl.imageOf(id)).name);
	const agents = $derived(runningAgents(s.view));
	function closeTo(close: () => void, to?: HTMLElement) {
		close();
		void tick().then(() => to?.focus());
	}
	function detailsKey(e: KeyboardEvent) {
		if (e.key !== 'Escape' || !detailsOpen) return;
		e.stopPropagation();
		detailsOpen = false;
		void tick().then(() => chevron?.focus());
	}

	// Measured, not assumed: Cancel, an error line or a taller box all change it (IMM-2491 review).
	let box: HTMLElement | undefined = $state();
	$effect(() => {
		if (!box) return;
		const el = box;
		const measure = () => (height = Math.ceil(el.getBoundingClientRect().height));
		measure();
		const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
		ro?.observe(el);
		return () => ro?.disconnect();
	});
</script>

{#snippet stopButton()}
	<StopTurn {ctrl} {s} />
{/snippet}
{#snippet rowControls()}
	<!-- IMM-3360, IMM-3377: beside the field, unfocused: the context ring and the agents count (the model, image and permission mode are in the chevron's panel, owner 2026-12-14). The composer folds them while the field has focus. -->
	<div class="row-tools" data-testid="composer-row-tools">
		{#if oncontext}
			<button type="button" class="ctx" data-testid="context-button" aria-haspopup="dialog" aria-expanded={contextOpen} onclick={(e) => oncontext(e.currentTarget)}>
				<span class="visually-hidden">Context used{s.session.compacting ? ', compacting' : ''}: </span>
				<span class="donut" style:--ring="{Math.round((percent ?? 0) * 3.6)}deg" aria-hidden="true"><span>{percent === null ? '-' : `${percent}%`}</span></span>
			</button>
		{/if}
		{#if onagents}
			<button type="button" class="agents" data-testid="agents-running" title="Agents running: show the agents" aria-haspopup="dialog" aria-expanded={agentsOpen} onclick={(e) => onagents(e.currentTarget)}>
				<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="9" cy="8" r="3.2" /><path d="M3 20c0-3.3 2.7-6 6-6s6 2.7 6 6" /><path d="M16 5.2a3 3 0 0 1 0 5.6M18 14.4c1.8.9 3 2.9 3 5.6" /></svg
				><span>{agents}</span><span class="visually-hidden">{` ${agents === 1 ? 'agent' : 'agents'} running`}</span>
			</button>
		{/if}
	</div>
{/snippet}
{#snippet chevronButton()}
	<button
		type="button"
		class="chevron"
		data-testid="composer-details-toggle"
		aria-label="Session details"
		aria-expanded={detailsOpen}
		aria-controls={detailsId}
		bind:this={chevron}
		onclick={() => (detailsOpen = !detailsOpen)}
	>
		<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false" class:flip={detailsOpen}><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="m6 9 6 6 6-6" /></svg>
	</button>
{/snippet}
{#snippet details()}
	<!-- The chevron's panel (IMM-3360), under a divider: the image and the profile or model, the status word, goal, filters and agents, then Restart and Stop. It replaces the gear's panel. -->
	<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
	<div class="details" id={detailsId} role="region" aria-label="Session details" data-testid="composer-details" onkeydown={detailsKey}>
		{#if composerWord}<p class="tool-state" data-testid="composer-state">{composerWord}</p>{/if}
		<!-- One wrapping row (IMM-3377): the controls sit side by side and flow onto further lines when the width is short. -->
		<div class="panel-row" data-testid="composer-details-row">
			{#if changeable}
				<button type="button" class="tool glyph" data-testid="details-image" aria-haspopup="dialog" aria-expanded={imageOpen} aria-label={`Change image: ${imageFull}`} title={imageFull} bind:this={imageButton} onclick={() => (imageOpen = true)}>
					<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 3 7.5 12 12l9-4.5L12 3Z" /><path d="m3 12 9 4.5 9-4.5M3 16.5 12 21l9-4.5" /></svg
					><span>{imageLinkLabel(imageFull)}</span>
				</button>
			{:else}
				<span class="tool glyph static" data-testid="details-image">{imageLinkLabel(imageFull)}</span>
			{/if}
			{#if modelEditable}
				<button type="button" class="tool glyph" data-testid="details-model" aria-haspopup="dialog" aria-expanded={modelOpen} aria-label={`Change model: ${s.session.model}`} title={s.session.model} bind:this={modelButton} onclick={() => (modelOpen = true)}>
					<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="6" width="12" height="12" rx="2" /><path d="M9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4" /></svg
					><span>{s.session.model}</span>
				</button>
			{:else}
				<span class="tool glyph static" data-testid="details-model">{s.session.model}</span>
			{/if}
			<PermissionModeControl
				mode={s.session.permission_mode}
				locked={s.session.permission_mode_locked ?? false}
				capped={s.session.permission_mode_capped ?? false}
				title={s.session.title}
				toggle={hasRunStatus(s.session.status)}
				onset={ctrl.setPermissionMode} />
			{@render goal?.()}
			{#if onfilters}
				<button type="button" class="tool" aria-label={filtersFailed ? 'Filters (your display settings could not be loaded)' : 'Filters'} aria-haspopup="dialog" aria-expanded={filtersOpen} onclick={(e) => onfilters(e.currentTarget)}
					>Filters{#if filtersFailed}<span data-testid="filters-failed"> !</span>{/if}</button
				>
			{/if}
			<RestartSession {ctrl} {s} />
			{#if turnRunning}<StopTurn {ctrl} {s} />{/if}
		</div>
	</div>
	<!-- The model and image choices open in a dialog (the panel is small); the dialog's Done, Escape or a pick close it and focus goes back to the control. -->
	<ModalDialog bind:open={modelOpen} opener={modelButton} title="Change model" titleID={`${uid}-model-title`} testid="change-model-backdrop">
		{#if modelOpen}<ChangeModel {ctrl} {s} {meID} list ondone={() => closeTo(() => (modelOpen = false), modelButton)} />{/if}
	</ModalDialog>
	<ModalDialog bind:open={imageOpen} opener={imageButton} title="Change image" titleID={`${uid}-image-title`} testid="change-image-backdrop">
		{#if imageOpen}<ChangeImage {ctrl} {s} list ondone={() => closeTo(() => (imageOpen = false), imageButton)} />{/if}
	</ModalDialog>
{/snippet}
{#snippet tools()}
	<!-- The status row's controls, folded into the options panel on a phone (IMM-3104): each keeps its own name. -->
	<div class="tools" data-testid="composer-tools">
		{#if composerWord}<p class="tool-state" data-testid="composer-state">{composerWord}</p>{/if}
		<div class="tool-row">
			{#if changeable}
				<div class="links" data-testid={reopenable(s) ? 'stopped-change' : 'session-links'}>
					{#if !rowShown}<ChangeModel {ctrl} {s} {meID} />{/if}
					<ChangeImage {ctrl} {s} />
				</div>
			{/if}
		</div>
		<div class="tool-row">
			{@render goal?.()}
			{#if !rowShown}<PermissionModeControl
				mode={s.session.permission_mode}
				locked={s.session.permission_mode_locked ?? false}
				capped={s.session.permission_mode_capped ?? false}
				title={s.session.title}
				toggle={hasRunStatus(s.session.status)}
				onset={ctrl.setPermissionMode} />{/if}
			{#if oncontext && !rowShown}
				<button type="button" class="tool" data-testid="context-button" aria-haspopup="dialog" aria-expanded={contextOpen} onclick={(e) => oncontext(e.currentTarget)}>
					{#if percent !== null}<span data-testid="context-fill"><span class="visually-hidden">Context used: </span>{percent}%{s.session.compacting ? ', compacting…' : ''}</span>{:else}Context{/if}
				</button>
			{/if}
			{#if onfilters}
				<button
					type="button"
					class="tool"
					aria-label={filtersFailed ? 'Filters (your display settings could not be loaded)' : 'Filters'}
					aria-haspopup="dialog"
					aria-expanded={filtersOpen}
					onclick={(e) => onfilters(e.currentTarget)}
					>Filters{#if filtersFailed}<span data-testid="filters-failed"> !</span>{/if}</button
				>
			{/if}
		</div>
	</div>
{/snippet}
<div class="follow" bind:this={box} class:compact>
	{#if !compact && !rowShown}
	<StatusRow {ctrl} {s} {filtersOpen} {filtersFailed} {onfilters} {agentsOpen} {onagents} {contextOpen} {oncontext} {goal}>
		{#snippet lead()}
			{#if turnRunning}<StopTurn {ctrl} {s} />{/if}
		{/snippet}
		{#snippet names()}
			<!-- Change model and Change image (IMM-2790), in the status row since IMM-2868; each hides itself where it is not offered. -->
			{#if s.session.status !== 'failed' && launchChangeable(s)}
				<div class="links" data-testid={reopenable(s) ? 'stopped-change' : 'session-links'}>
					<ChangeModel {ctrl} {s} {meID} />
					<ChangeImage {ctrl} {s} />
				</div>
			{/if}
		{/snippet}
	</StatusRow>
	{/if}
	<WaitingBar {ctrl} {s} pinned={height} />
	<!-- Allow all (IMM-2582): with more than one prompt waiting, under the waiting bar that names them. -->
	<AllowAll pending={pendingToAllow(heldPermissions(s.view))} title={s.session.title} answer={ctrl.answerPrompt} />
	{#if ctrl.cancelFailure}<p class="error" role="alert">{ctrl.cancelFailure}</p>{/if}
	{#if s.session.settings_changed && restartable(s)}
		<!-- A secret, the instructions or the image's resources changed after this harness launched (IMM-2641). -->
		<p class="settings-note" role="status" data-testid="settings-note">
			<span>Project settings changed. Restart to apply.</span>
			<RestartSession {ctrl} {s} />
		</p>
	{/if}
	{#if s.session.status === 'failed'}
		<!-- A failed session never resumes (the server answers 409), so there is nothing to type into (IMM-2618). -->
		<p class="failed-note" role="status" data-testid="failed-note">
			This session failed and cannot take more messages. Its stream is above; start a new session to continue the work.
		</p>
	{:else if s.session.single_reply}
		<!-- The server refuses a message to a single-reply session (409): say so rather than offer a box that sends nowhere. A dispatched sub-agent never resumes (IMM-3108): its parent is the one to message. Static text: no role="status". -->
		{#if !s.session.parent_session_id}
			<p class="failed-note" data-testid="single-reply-note">This conversation takes one message.</p>
		{:else if s.session.status === 'running' || s.session.status === 'queued'}
			<p class="failed-note" data-testid="single-reply-note">This sub-agent is working on its task.</p>
		{:else}
			<p class="failed-note" data-testid="single-reply-note">This sub-agent has finished and can't be resumed. To follow up, message its parent session{parentTitle ? `, ${parentTitle}` : ''}.</p>
		{/if}
	{:else if reopenable(s)}
		<!-- A stopped session takes no message (the server answers 409): Resume reopens it from here (IMM-2641). -->
		<p class="resume-note" data-testid="resume-note">
			<span>This session was stopped.</span>
			<button type="button" class="resume" data-testid="resume-button" disabled={ctrl.reopening} onclick={ctrl.resume}>{ctrl.reopening ? 'Resuming…' : 'Resume'}</button>
		</p>
		{#if ctrl.resumeError}<p class="error" role="alert">{ctrl.resumeError}</p>{/if}
	{:else}
	{#if restarted(s)}
		<!-- Restart ends the harness; it relaunches on the next message, not at once (IMM-2641). -->
		<p class="restarted-note" role="status" data-testid="restarted-note">{RESTARTED_NOTE}</p>
	{/if}
	{#if chatOnly}
		<p class="chat-only-note" data-testid="composer-not-sent">{notSentNote(nameOf(s.session.created_by) ?? 'the owner')} Your messages go to the chat for everyone here; the agent does not receive them.</p>
	{/if}
	<Composer
		action={rowShown && turnRunning && !ctrl.hasFollowContent ? stopButton : undefined}
		inline
		label="Follow-up"
		bind:value={ctrl.followUp}
		disabled={!ctrl.followOpen}
		onkeydown={(e) => enterToSend(e, ctrl.canFollowUp, ctrl.sendFollowUp)}
		attachLocked={ctrl.sending}
		placeholder={composerPlaceholder(s)}
		tray={ctrl.followTray}
		inputSupport={ctrl.followInputSupport}
		actionLabel={ctrl.sending ? 'Sending…' : 'Send'}
		onaction={ctrl.sendFollowUp}
		actionDisabled={!ctrl.canFollowUp}
		showOptions={false}
		controls={rowShown ? rowControls : undefined}
		trailing={rowShown ? chevronButton : undefined}
		mentionCandidates={candidates}
		mentionError={people?.membersError ? "Couldn't load project members" : ''}
		bind:mentioned={ctrl.followMentions}
		onmentionopen={people ? () => people.ensureMembers() : undefined}
	/>
	{#if rowShown && detailsOpen}{@render details()}{/if}

	{/if}
	{#if compact && !composerShown}
		<!-- Nothing to type into (stopped, failed, one reply), so the controls have no composer to fold into: one button opens them here. -->
		<div class="fallback">
			<button type="button" class="tool" aria-expanded={toolsOpen} aria-controls="follow-tools" aria-label="Session controls" onclick={() => (toolsOpen = !toolsOpen)}>Controls</button>
			<div id="follow-tools" hidden={!toolsOpen}>{@render tools()}</div>
		</div>
	{/if}
	{#if ctrl.followError}<p class="error" role="alert">{ctrl.followError}</p>{/if}
</div>

<style>
	.error {
		color: var(--red);
	}

	.chat-only-note {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s, 0.85rem);
	}

	.settings-note,
	.restarted-note,
	.resume-note {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.4rem 0.75rem;
		margin: 0;
		padding: 0.4rem 0.2rem;
		font-size: var(--text-s, 0.85rem);
	}

	.resume {
		font: inherit;
		padding: 0.4rem 0.8rem;
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
		background: transparent;
		color: inherit;
		cursor: pointer;
	}

	.resume[disabled] {
		opacity: 0.5;
		cursor: not-allowed;
	}

	.failed-note {
		margin: 0;
		padding: 0.4rem 0.2rem;
		color: var(--ink-dim);
		font-size: var(--text-s, 0.85rem);
	}

	/* Stays in reach at the bottom of the viewport while the stream scrolls (IMM-2402). */
	.follow {
		position: sticky;
		bottom: 0;
		z-index: 1;
		display: grid;
		gap: 0.5rem;
		/* Glass where the palette has it (IMM-3486); the app.css defaults are --page, no filter and the divider. */
		background: var(--glass);
		-webkit-backdrop-filter: var(--glass-blur);
		backdrop-filter: var(--glass-blur);
		padding: 0.5rem 0 max(0.5rem, env(safe-area-inset-bottom));
		border-top: 1px solid var(--glass-edge);
	}

	/* The glass (IMM-3486): where backdrop-filter is not supported, or reduced transparency is asked for, the bar takes
	   the palette's solid fill. With the app.css defaults both are --page and the filter is none. */
	@supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
		.follow {
			background: var(--glass-solid);
		}
	}
	@media (prefers-reduced-transparency: reduce) {
		.follow {
			background: var(--glass-solid);
			-webkit-backdrop-filter: none;
			backdrop-filter: none;
		}
	}

	/* The model and image links (IMM-2790, in the status row since IMM-2868): the box has no box of its own, so the two
	   links are items of the row and clip with their ellipsis, and a confirmation can take a line below it. */
	.links {
		display: contents;
	}

	.tools {
		display: grid;
		gap: 0.5rem;
		padding-bottom: 0.5rem;
	}

	.tool-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.25rem 0.5rem;
	}

	/* IMM-3314: the controls beside the field on a phone; the field folds them on focus (Composer). */
	.row-tools {
		display: flex;
		align-items: center;
		gap: 0.25rem;
		min-width: 0;
	}

	.row-tools > :global(*) {
		min-width: 0;
	}

	.ctx {
		display: inline-flex;
		flex: none;
		align-items: center;
		justify-content: center;
		min-width: var(--touch, 44px);
		min-height: var(--touch, 44px);
		padding: 0;
		border: none;
		background: transparent;
		color: inherit;
		cursor: pointer;
	}

	.donut {
		display: grid;
		place-items: center;
		width: 2.4rem;
		height: 2.4rem;
		border-radius: 50%;
		background: conic-gradient(var(--accent) var(--ring), var(--divider) 0);
		font-size: 0.6rem;
		font-weight: 600;
	}

	.donut > span {
		display: grid;
		place-items: center;
		width: calc(100% - 4px);
		height: calc(100% - 4px);
		border-radius: 50%;
		background: var(--page);
	}

	.tool-row:empty {
		display: none;
	}

	.tool-state {
		margin: 0;
		font-weight: 600;
	}

	.tool {
		min-height: var(--control-h, 1.75rem);
		padding: 0 0.75rem;
		font: inherit;
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
		background: transparent;
		color: inherit;
		cursor: pointer;
	}

	/* IMM-3360: the chevron at the row's far right, and the panel it opens under a divider. */
	.agents {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		min-height: var(--control-h, 1.75rem);
		padding: 0 0.3rem;
		font: inherit;
		border: none;
		background: transparent;
		color: var(--ink-dim);
		cursor: pointer;
	}

	.chevron {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--control-h, 1.75rem);
		min-height: var(--control-h, 1.75rem);
		padding: 0;
		border: none;
		border-radius: 0.35rem;
		background: transparent;
		color: var(--ink-dim);
		cursor: pointer;
	}

	.chevron:hover,
	.chevron[aria-expanded='true'] {
		color: inherit;
		background: color-mix(in srgb, currentColor 10%, transparent);
	}

	.chevron svg.flip {
		transform: rotate(180deg);
	}

	.details {
		display: grid;
		gap: 0.5rem;
		padding-top: 0.5rem;
		border-top: 1px solid var(--divider);
	}

	/* IMM-3377: one row that wraps, on a phone and a desktop alike. */
	.panel-row {
		display: flex;
		flex-flow: row wrap;
		align-items: center;
		gap: 0.25rem 0.5rem;
		min-width: 0;
	}

	.panel-row > :global(*) {
		min-width: 0;
	}

	.glyph {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		max-width: 100%;
	}

	.glyph > span {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.static {
		border-color: transparent;
		color: var(--ink-dim);
	}

	/* A phone: the composer stays reachable. It scrolls inside itself when the options (or the keyboard shrinking
	   the viewport, interactive-widget=resizes-content) leave it taller than most of the screen, so the stream
	   keeps a strip above it; fields are 16px so iOS does not zoom on focus; every control is a touch target. */
	@media (max-width: 640px) {
		.follow {
			max-height: 60dvh;
			overflow-y: auto;
			overscroll-behavior: contain;
		}

		.resume {
			min-height: var(--touch, 44px);
			flex: 1 1 auto;
		}
	}
</style>
