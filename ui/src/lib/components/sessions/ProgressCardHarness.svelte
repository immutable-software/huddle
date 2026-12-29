<script lang="ts">
	import type { LabEvent } from '$lib/api';
	import type { SessionProgress } from '$lib/api/progress';
	import type { getSessionProgress } from '$lib/api/progress';
	import ProgressCard from './ProgressCard.svelte';

	/** A test stand-in for the thread: holds the events and the bound gauge the way a session's Conv does. */
	let { conv, api }: { conv: { events: LabEvent[]; progress?: SessionProgress | null }; api: typeof getSessionProgress } = $props();
</script>

<ProgressCard projectID="p" sessionID="s" events={conv.events} bind:progress={conv.progress} {api} />
