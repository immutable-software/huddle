<script lang="ts">
	import WorkflowRunRow from '$lib/components/WorkflowRunRow.svelte';
	import RowActions from '$lib/components/RowActions.svelte';
	import type { RowAction } from '$lib/components/rowActions';

	// Test harness (RowActions.test.ts): a workflow run's row with its hover toolbar (IMM-3328).
	let { list }: { list: RowAction[] } = $props();
</script>

<WorkflowRunRow name="Workflow X" href="/runs/r1">
	{#snippet actions()}<RowActions actions={list} label="Workflow X" />{/snippet}
</WorkflowRunRow>
