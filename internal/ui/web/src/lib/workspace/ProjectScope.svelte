<script lang="ts">
	import { ChevronsUpDown, FolderKanban, FolderX, Layers } from '@lucide/svelte';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { t } from '#lib/i18n/index.svelte.js';
	import { scope, setScope, scopeLabel, NONE } from './scope.svelte.js';

	// The project the whole panel shows, beside the workspace switcher: every
	// project, one of them, or what is in no project.
	const label = $derived(scopeLabel());
	const Icon = $derived(!scope.project ? Layers : scope.project === NONE ? FolderX : FolderKanban);
</script>

<DropdownMenu.Root>
	<DropdownMenu.Trigger
		aria-label={`${t('Project')}: ${label}`}
		class="touch-area relative flex max-w-32 min-w-0 items-center gap-1.5 rounded-md px-2 py-1 text-sm text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-2 data-[state=open]:bg-accent md:h-9 md:max-w-56 md:gap-2 md:rounded-lg md:border md:px-3 md:text-foreground"
	>
		<Icon class={['size-3.5 shrink-0', scope.project && 'text-layer-flow']} />
		<!-- On a narrow phone the icon says it; the workspace keeps room for its name. -->
		<span class={['min-w-0 flex-1 truncate text-left max-[420px]:sr-only', scope.project && 'text-foreground']}>{label}</span>
		<ChevronsUpDown class="size-3.5 shrink-0" />
	</DropdownMenu.Trigger>
	<DropdownMenu.Content side="bottom" align="start" class="max-h-96 w-60">
		<DropdownMenu.Group>
			<DropdownMenu.Label class="text-xs font-normal text-muted-foreground">{t('scope.help')}</DropdownMenu.Label>
		</DropdownMenu.Group>
		<DropdownMenu.Separator />
		<DropdownMenu.RadioGroup value={scope.project || 'all'} onValueChange={(v) => setScope(v === 'all' ? '' : v)}>
			<DropdownMenu.RadioItem closeOnSelect value="all">{t('All projects')}</DropdownMenu.RadioItem>
			{#each scope.projects as p (p.id)}
				<DropdownMenu.RadioItem closeOnSelect value={p.id}><span class="truncate">{p.name}</span></DropdownMenu.RadioItem>
			{/each}
			<DropdownMenu.RadioItem closeOnSelect value={NONE}>{t('No project')}</DropdownMenu.RadioItem>
		</DropdownMenu.RadioGroup>
	</DropdownMenu.Content>
</DropdownMenu.Root>
