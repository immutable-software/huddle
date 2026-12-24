<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { SIGN_IN_PATH } from '$lib/api';
	import { describeSignInReturn, peekSignInReturn, type SignInTarget } from '$lib/signInReturn';

	/**
	 * The signed-out page (IMM-3615): one button, Continue with Google, a full page load because sign-in is a server
	 * redirect. From a shared link it names what was shared, read from the stored return address (a signed-out visitor
	 * may call no API). `?sign_in=failed` shows that Google did not finish signing the visitor in.
	 */
	let target = $state<SignInTarget | null>(null);
	const failed = $derived(page.url.searchParams.get('sign_in') === 'failed');
	onMount(() => {
		const back = peekSignInReturn();
		target = back === null ? null : describeSignInReturn(back);
	});

	const shared = $derived(target !== null);
	const noun = $derived(target?.kind === 'file' ? 'the file' : target?.kind === 'session' ? 'the session' : target?.kind === 'project' ? 'the project' : 'it');
</script>

<main class="si">
	<div class="left">
		<div class="brand"><span class="mark" aria-hidden="true">H</span>Huddle</div>
		<section class="card" aria-labelledby="si-title">
			<span class="mark big" aria-hidden="true">H</span>
			<h1 id="si-title">{shared ? 'Sign in to continue' : 'Sign in to Huddle'}</h1>
			<p class="sub">{shared ? 'Someone shared this with you.' : 'New or returning, it is the same button.'}</p>
			{#if failed}
				<p class="err" role="alert">Google did not finish signing you in. Try again, or use another account.</p>
			{/if}
			{#if target}
				<div class="ctx" data-testid="shared-link">
					<span class="fic" aria-hidden="true">
						<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2.5H7a2 2 0 0 0-2 2v15a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V7.5z" /><path d="M14 2.5v5h5M8.5 13h7M8.5 17h5" /></svg>
					</span>
					<div>
						{#if target.kind === 'file'}
							<b>{target.file} in {target.project}</b>
						{:else if target.kind === 'session'}
							<b>A session in {target.project}</b>
						{:else if target.kind === 'project'}
							<b>The project {target.project}</b>
						{:else}
							<b>A link</b>
						{/if}
						<span>Sign in to open {noun === 'it' ? 'it' : `${noun} you were sent`}.</span>
					</div>
				</div>
			{/if}
			<!-- A full page load: sign-in is a server redirect, not an app route. -->
			<a class="go" href={SIGN_IN_PATH} data-sveltekit-reload>
				<svg class="g" viewBox="0 0 24 24" aria-hidden="true"><path class="gb" d="M23.5 12.3c0-.8-.1-1.6-.2-2.3H12v4.5h6.5a5.6 5.6 0 0 1-2.4 3.6v3h3.9c2.3-2.1 3.5-5.2 3.5-8.8z" /><path class="gg" d="M12 24c3.2 0 6-1.1 7.9-2.9l-3.9-3c-1.1.7-2.4 1.2-4 1.2-3.1 0-5.7-2.1-6.6-4.9h-4v3.1A12 12 0 0 0 12 24z" /><path class="gy" d="M5.4 14.4a7.2 7.2 0 0 1 0-4.7V6.6h-4a12 12 0 0 0 0 10.8z" /><path class="gr" d="M12 4.8c1.8 0 3.3.6 4.6 1.8l3.4-3.4A12 12 0 0 0 1.4 6.6l4 3.1C6.3 6.9 8.9 4.8 12 4.8z" /></svg>
				Continue with Google
			</a>
			<p class="fine">
				{#if shared}
					You go straight there after signing in.
				{:else}
					New here? You get an account and name your organization next. Already invited? You land in the organization that added you.
				{/if}
			</p>
		</section>
	</div>
	<aside class="right" aria-hidden="true">
		<div class="shot">
			<div class="bar"><span class="pip"></span><b>Fix flaky checkout test</b><span>web-shop · sonnet</span></div>
			<div class="stream">
				<div class="bubble">The checkout test fails about one run in five on CI. Find out why and fix it.</div>
				<div class="agent"><span class="who">Agent</span>It waits on a fixed 200 ms timeout before the cart total renders. On a slow runner the total arrives later.</div>
				<div class="tools"><span class="t">Read cart.test.ts</span><span class="t">Bash npm test -- --repeat 20</span><span class="t">Edit cart.test.ts</span></div>
				<div class="ask"><div class="q">Allow: git push origin fix/checkout-wait</div><div class="row"><span class="b primary">Allow</span><span class="b">Deny</span></div></div>
				<div class="pr"><span class="chip">PR 214 · checks passing</span>Waits for the total instead of a timer; 20 of 20 runs green.</div>
			</div>
		</div>
		<p class="quote">Agents work in their own sandboxes. You answer, approve and merge, from any device.</p>
	</aside>
</main>

<style>
	.si {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 0;
		justify-items: stretch;
		min-height: 100dvh;
		/* The page fills the viewport: a signed-out visitor has no app shell (AppShell.svelte). */
		background: var(--page);
		color: var(--ink);
	}
	.left {
		display: flex;
		flex-direction: column;
		padding: 1.75rem 3rem;
		min-width: 0;
	}
	.brand {
		display: flex;
		align-items: center;
		gap: var(--space-s);
		font-weight: 700;
	}
	.mark {
		width: 1.6rem;
		height: 1.6rem;
		border-radius: var(--radius-s);
		background: var(--accent);
		color: var(--text-on-accent);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		font-weight: 800;
	}
	.mark.big {
		width: 2.75rem;
		height: 2.75rem;
		border-radius: 0.8rem;
		font-size: 1.4rem;
		margin-bottom: var(--space-m);
	}
	/* The form block is centred in the left half, 380px wide as in the mockup. */
	.card {
		margin: auto;
		width: min(100%, 23.75rem);
		display: grid;
		gap: var(--space-m);
	}
	h1 {
		font-size: 1.75rem;
		letter-spacing: -0.02em;
		margin: 0;
	}
	.sub {
		margin: calc(-1 * var(--space-s)) 0 0;
		color: var(--ink-dim);
	}
	.err {
		margin: 0;
		padding: var(--space-s) var(--space-m);
		border: var(--edge-control) solid var(--tone-orange);
		border-radius: var(--radius-s);
		background: var(--surface);
	}
	.ctx {
		display: flex;
		gap: var(--space-s);
		align-items: center;
		border: var(--edge-control) solid var(--divider);
		background: var(--surface-raised);
		border-radius: var(--radius-m);
		padding: var(--space-s) var(--space-m);
	}
	.fic {
		width: 2rem;
		height: 2rem;
		border-radius: var(--radius-s);
		background: var(--surface);
		color: var(--ink-dim);
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
	}
	.ctx b {
		display: block;
		overflow-wrap: anywhere;
	}
	.ctx span:not(.fic) {
		color: var(--ink-dim);
		font-size: var(--text-s);
	}
	.go {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-s);
		min-height: var(--touch);
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-s);
		background: var(--surface-raised);
		color: inherit;
		font-weight: var(--font-semibold);
		text-decoration: none;
	}
	.go:hover {
		background: var(--hover);
	}
	.g {
		width: 1.1rem;
		height: 1.1rem;
	}
	.gb {
		fill: var(--tone-blue);
	}
	.gg {
		fill: var(--tone-green);
	}
	.gy {
		fill: var(--tone-amber);
	}
	.gr {
		fill: var(--tone-red);
	}
	.fine {
		margin: 0;
		font-size: var(--text-s);
		color: var(--ink-dim);
	}
	.right {
		background: linear-gradient(160deg, color-mix(in srgb, var(--accent) 8%, var(--surface)), var(--surface));
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		padding: 3rem;
		gap: var(--space-m);
		min-width: 0;
	}
	/* The card and its caption share one column, 470px as in the mockup. */
	.right > * {
		width: min(100%, 29.4rem);
	}
	.shot {
		width: min(100%, 29.4rem);
		background: var(--surface-raised);
		border: var(--edge-control) solid var(--divider);
		border-radius: var(--radius-l);
		box-shadow: var(--graph-shadow);
		overflow: hidden;
		font-size: var(--text-s);
	}
	.bar {
		display: flex;
		align-items: center;
		gap: var(--space-s);
		padding: var(--space-s) var(--space-m);
		border-bottom: var(--edge-control) solid var(--divider);
	}
	.bar b {
		white-space: nowrap;
	}
	.bar span:last-child,
	.who {
		color: var(--ink-dim);
	}
	.pip {
		width: 0.55rem;
		height: 0.55rem;
		border-radius: 50%;
		background: var(--tone-green);
	}
	.stream {
		padding: var(--space-m);
		display: grid;
		gap: var(--space-s);
	}
	.bubble {
		justify-self: start;
		background: var(--accent);
		color: var(--text-on-accent);
		padding: var(--space-xs) var(--space-s);
		border-radius: var(--radius-m);
	}
	.who {
		display: block;
	}
	.tools {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
	}
	.t {
		border: var(--edge-control) solid var(--divider);
		border-radius: var(--radius-s);
		padding: 0 var(--space-xs);
		font-family: var(--font-mono);
		background: var(--surface);
		white-space: nowrap;
	}
	.ask {
		border: var(--edge-control) solid var(--pip-needs-input);
		border-radius: var(--radius-m);
		padding: var(--space-s);
	}
	.q {
		font-weight: var(--font-semibold);
		margin-bottom: var(--space-xs);
	}
	.row {
		display: flex;
		gap: var(--space-xs);
	}
	.b {
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-s);
		padding: 0 var(--space-s);
	}
	.b.primary {
		background: var(--accent);
		color: var(--text-on-accent);
		border-color: var(--accent);
	}
	.pr {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-s);
		color: var(--ink-dim);
	}
	.chip {
		border: var(--edge-control) solid var(--divider);
		border-radius: 999px;
		padding: 0 var(--space-s);
		color: var(--tone-green);
		font-weight: var(--font-semibold);
		white-space: nowrap;
	}
	.quote {
		margin: 0;
		max-width: 29.4rem;
		color: var(--ink-dim);
	}
	@media (max-width: 640px) {
		.si {
			grid-template-columns: 1fr;
		}
		.left {
			padding: var(--space-m);
		}
		.card {
			margin: 4rem 0 auto;
			width: 100%;
		}
		.right {
			display: none;
		}
	}
</style>
