<script lang="ts">
	// The address of its own an app has. It is saved apart from the rest of the
	// app, with its own button (half a name typed is another name), and under it
	// is how it is doing, until it works.
	import { onDestroy, untrack } from 'svelte';
	import { CircleCheck, ExternalLink, TriangleAlert } from '@lucide/svelte';
	import { api, ApiError } from '#lib/api.js';
	import { confirmAction } from '#lib/ask/ask.svelte.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { i18n, t } from '#lib/i18n/index.svelte.js';
	import { said } from '#lib/i18n/said.js';
	import { wsPath } from '#lib/session.svelte.js';
	import type { AppAddress } from '#lib/types.js';
	import { hostIn } from './host.js';

	let { appId, domain, onsaved }: { appId: string; domain: string; onsaved: (now: AppAddress) => void } = $props();

	const path = $derived(wsPath(`/apps/${appId}/address`));
	let text = $state(untrack(() => domain));
	let now = $state<AppAddress | null>(null);
	let saving = $state(false);
	let error = $state('');

	// Somebody points the name at the server while this is open: it is looked
	// at again until people can open the app there.
	const AGAIN = 5000;
	let timer: ReturnType<typeof setTimeout> | undefined;
	let gone = false;
	onDestroy(() => {
		gone = true;
		clearTimeout(timer);
	});
	async function look() {
		clearTimeout(timer);
		try {
			now = await api.get<AppAddress>(path);
		} catch {
			// what is on the screen stays, and it asks again
		}
		if (!gone && now?.state !== 'ok' && now?.state !== 'off') timer = setTimeout(look, AGAIN);
	}
	if (untrack(() => domain)) void look();

	// What the server has to say about it: why it does not open yet or, once it
	// does, what else is good to know. With nothing to say, who does the HTTPS.
	const message = $derived(now?.message ? said(now.message, '', i18n.locale) : '');
	const note = $derived.by(() => {
		if (now?.state !== 'ok') return '';
		if (message || !now.https) return message;
		return now.https === 'own' && !now.url?.startsWith('https:') ? '' : t('app.domain.https.' + now.https);
	});

	const wanted = $derived(hostIn(text));
	async function save() {
		if (saving || wanted === domain) return;
		if (!wanted && !(await confirmAction({ title: t('app.domain.remove', { name: domain }), body: t('app.domain.remove.body'), action: t('Remove'), destructive: true }))) {
			text = domain;
			return;
		}
		saving = true;
		error = '';
		clearTimeout(timer);
		try {
			const saved = await api.put<AppAddress | undefined>(path, { domain: wanted });
			now = saved ?? (await api.get<AppAddress>(path));
			text = now.domain;
			onsaved(now);
			if (now.state === 'waiting' || now.state === 'error') timer = setTimeout(look, AGAIN);
		} catch (e) {
			error = e instanceof ApiError ? e.message : t('error.generic');
		} finally {
			saving = false;
		}
	}
</script>

<Field.Field data-invalid={!!error || undefined}>
	<Field.FieldLabel for="a-domain">{t('app.domain')}</Field.FieldLabel>
	<div class="flex gap-2">
		<Input
			id="a-domain"
			class="min-w-0 flex-1 font-mono"
			bind:value={text}
			placeholder="shop.example.com"
			inputmode="url"
			autocomplete="off"
			autocapitalize="none"
			spellcheck="false"
			aria-invalid={!!error || undefined}
			oninput={() => (error = '')}
			onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), save())}
		/>
		<Button variant="outline" class="max-sm:h-10" disabled={saving || wanted === domain} onclick={save}>
			{#if saving}<Spinner data-icon="inline-start" />{/if}{t('Save')}
		</Button>
	</div>
	{#if error}<Field.FieldError>{error}</Field.FieldError>{/if}
	<Field.FieldDescription>{t('app.domain.help')}</Field.FieldDescription>
	{#if domain && now?.domain === domain}
		<div class="grid gap-1 rounded-md border bg-muted/40 p-2.5 text-[13px]" role="status">
			<p class="flex items-start gap-2">
				{#if now.state === 'ok'}<CircleCheck class="mt-0.5 size-4 shrink-0 text-success" />
				{:else if now.state === 'waiting'}<Spinner class="mt-0.5 shrink-0" aria-hidden="true" />
				{:else}<TriangleAlert class="mt-0.5 size-4 shrink-0 {now.state === 'error' ? 'text-destructive' : 'text-warning'}" />{/if}
				<span class="min-w-0 break-words">{(now.state !== 'ok' && message) || t('app.domain.is.' + now.state)}</span>
			</p>
			{#if now.state === 'ok' && now.url}
				<a class="ml-6 inline-flex min-w-0 items-center gap-1.5 font-mono text-xs underline underline-offset-4 pointer-coarse:min-h-10" href={now.url} target="_blank" rel="noopener">
					<span class="break-all">{now.url}</span><ExternalLink class="size-3.5 shrink-0" />
				</a>
			{/if}
			{#if note}<p class="ml-6 text-xs text-pretty text-muted-foreground">{note}</p>{/if}
		</div>
	{/if}
</Field.Field>
