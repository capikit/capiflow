<script lang="ts">
	// The names a field can be filled with, for the input whose `list` is this
	// id: any other text goes too.
	import type { CapiboxThing, ParamSpec } from '#lib/types.js';
	import { about, namesOf, useCapibox } from './names.js';

	let { id, pick }: { id: string; pick: NonNullable<ParamSpec['pick']> } = $props();

	const connection = useCapibox();
	let names = $state<CapiboxThing[]>([]);
	$effect(() => {
		let wanted = true; // an answer about another capibox comes too late
		namesOf(pick, connection()).then((list) => wanted && (names = list));
		return () => (wanted = false);
	});
</script>

<datalist {id}>
	{#each names as x (x.name)}<option value={x.name}>{about(x)}</option>{/each}
</datalist>
