<script lang="ts">
	// The capibox of the whole server (administrators): where code in other
	// languages runs, and what answers at the addresses of the apps.
	import { onMount } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { CircleCheck, FileCode, TriangleAlert } from '@lucide/svelte';
	import { api, ApiError } from '#lib/api.js';
	import { confirmAction } from '#lib/ask/ask.svelte.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { i18n, t } from '#lib/i18n/index.svelte.js';
	import { said } from '#lib/i18n/said.js';
	import type { CapiboxStatus } from '#lib/types.js';

	let s = $state<CapiboxStatus | null>(null);
	let missing = $state('');
	let form = $state({ url: '', apiKey: '', workspace: '', container: '' });
	let busy = $state<'' | 'save' | 'test' | 'remove'>('');
	/** What the capibox said to what is typed, before it is saved. */
	let tested = $state('');
	/** What was refused: the box it is about ("" for the whole form) and why. */
	let wrong = $state({ box: '', why: '' });

	const why = (e: unknown) => (e instanceof ApiError ? e.message : t('error.generic'));
	async function load() {
		s = await api.get<CapiboxStatus>('/capibox');
		form = { url: s.url, apiKey: '', workspace: s.workspace, container: s.container };
	}
	onMount(() => void load().catch((e) => (missing = why(e))));

	const fixed = $derived(s?.from === 'config');
	const changed = $derived(!!s && (!!form.apiKey.trim() || (['url', 'workspace', 'container'] as const).some((k) => form[k].trim() !== s![k])));
	const typed = () => ({ url: form.url.trim(), workspace: form.workspace.trim(), ...(form.apiKey.trim() && { apiKey: form.apiKey.trim() }) });

	function forget() {
		tested = '';
		wrong = { box: '', why: '' };
	}
	async function doing(what: typeof busy, work: () => Promise<unknown>) {
		if (busy) return;
		busy = what;
		forget();
		try {
			await work();
		} catch (e) {
			const field = (e instanceof ApiError && e.field) || '';
			wrong = { box: field in form ? field : '', why: why(e) };
		} finally {
			busy = '';
		}
	}
	const save = (e: SubmitEvent) => {
		e.preventDefault();
		void doing('save', async () => {
			await api.put('/capibox', { ...typed(), container: form.container.trim() });
			await load();
			toast.success(t('Saved'));
		});
	};
	const test = () =>
		doing('test', async () => {
			const { version } = await api.post<{ version: string }>('/capibox/test', typed());
			tested = t('capibox.works', { version });
		});
	async function remove() {
		if (!(await confirmAction({ title: t('capibox.remove'), body: t('capibox.remove.body'), action: t('Remove'), destructive: true }))) return;
		await doing('remove', async () => {
			await api.del('/capibox');
			await load();
		});
	}
</script>

{#snippet outcome(ok: boolean, text: string)}
	<p class="flex items-start gap-2 text-[13px]">
		{#if ok}<CircleCheck class="mt-0.5 size-4 shrink-0 text-success" />{:else}<TriangleAlert class="mt-0.5 size-4 shrink-0 text-destructive" />{/if}
		<span class="min-w-0 break-words">{text}</span>
	</p>
{/snippet}

{#snippet refusal(box: string)}
	{#if wrong.why && wrong.box === box}<Field.Error>{wrong.why}</Field.Error>{/if}
{/snippet}

<div class="rounded-xl border bg-card p-4">
	{#if missing}
		<p class="text-sm text-muted-foreground">{missing}</p>
	{:else if !s}
		<Spinner />
	{:else}
		<div class="grid gap-1.5" role="status">
			{#if s.state === 'ok'}
				{@render outcome(true, t('capibox.works', { version: s.version ?? '' }))}
			{:else if s.state === 'error'}
				{@render outcome(false, t('capibox.fails', { why: said(s.message ?? '', '', i18n.locale) }))}
			{/if}
			<p class="text-[13px] text-pretty text-muted-foreground">{t('capibox.code.' + (s.code || 'none'))}</p>
		</div>

		{#if fixed}
			<Alert.Root class="mt-4">
				<FileCode />
				<Alert.Description>{t('capibox.config')}</Alert.Description>
			</Alert.Root>
		{/if}

		<form class="mt-5" onsubmit={save} oninput={forget}>
			<Field.Group class="gap-4">
				<div class="grid gap-4 sm:grid-cols-2">
					<Field.Field data-invalid={wrong.box === 'url' || undefined}>
						<Field.Label for="capibox-url">{t('Address')}</Field.Label>
						<Input id="capibox-url" aria-invalid={wrong.box === 'url' || undefined} inputmode="url" bind:value={form.url} disabled={fixed} required autocomplete="off" spellcheck="false" placeholder="https://box.example.com" />
						{@render refusal('url')}
					</Field.Field>
					<Field.Field data-invalid={wrong.box === 'apiKey' || undefined}>
						<Field.Label for="capibox-key">{t('API key')}</Field.Label>
						<Input id="capibox-key" aria-invalid={wrong.box === 'apiKey' || undefined} type="password" bind:value={form.apiKey} disabled={fixed} required={!s.hasKey} autocomplete="off" placeholder={s.hasKey ? t('capibox.key.set') : ''} />
						{@render refusal('apiKey')}
						{#if !fixed}<Field.Description>{t(s.hasKey ? 'capibox.key.keep' : 'capibox.key.help')}</Field.Description>{/if}
					</Field.Field>
					<Field.Field data-invalid={wrong.box === 'workspace' || undefined}>
						<Field.Label for="capibox-workspace">{t('capibox.workspace')}</Field.Label>
						<Input id="capibox-workspace" aria-invalid={wrong.box === 'workspace' || undefined} bind:value={form.workspace} disabled={fixed} autocomplete="off" spellcheck="false" />
						{@render refusal('workspace')}
						<Field.Description>{t('capibox.workspace.help')}</Field.Description>
					</Field.Field>
					<Field.Field data-invalid={wrong.box === 'container' || undefined}>
						<Field.Label for="capibox-container">{t('capibox.container')}</Field.Label>
						<Input id="capibox-container" aria-invalid={wrong.box === 'container' || undefined} bind:value={form.container} disabled={fixed} autocomplete="off" spellcheck="false" />
						{@render refusal('container')}
						<Field.Description>{t('capibox.container.help')}</Field.Description>
					</Field.Field>
				</div>
				<div role="status" class="empty:hidden">{#if tested}{@render outcome(true, tested)}{/if}</div>
				{@render refusal('')}
				<div class="flex flex-wrap gap-2">
					{#if !fixed}
						<Button type="submit" class="max-sm:h-10" disabled={!!busy || !changed}>{#if busy === 'save'}<Spinner data-icon="inline-start" />{/if}{t('Save')}</Button>
					{/if}
					<Button type="button" variant="outline" class="max-sm:h-10" disabled={!!busy || !form.url.trim()} onclick={test}>
						{#if busy === 'test'}<Spinner data-icon="inline-start" />{/if}{t('Test')}
					</Button>
					{#if s.from === 'panel'}
						<Button type="button" variant="ghost" class="ml-auto text-destructive max-sm:h-10" disabled={!!busy} onclick={remove}>{t('Remove')}</Button>
					{/if}
				</div>
			</Field.Group>
		</form>
	{/if}
</div>
