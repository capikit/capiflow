import { api, ApiError } from '#lib/api.js';
import { wsPath } from '#lib/session.svelte.js';
import { t } from '#lib/i18n/index.svelte.js';

/** One try of a connection (the server signs in with it and leaves), and
 *  what came of it, to show where it was asked. */
export class Trial {
	busy = $state(false);
	ok = $state<boolean | null>(null);
	text = $state('');
	/** The words of the service, when it refused. */
	detail = $state('');

	/** Tries a saved connection (its id), or what is typed in a form. */
	async run(id: string, body: { type?: string; data?: Record<string, unknown> } = {}) {
		this.busy = true;
		this.clear();
		try {
			await api.post(wsPath(id ? `/credentials/${id}/test` : '/credentials/test'), body);
			this.ok = true;
			this.text = t('cred.works');
		} catch (e) {
			this.ok = false;
			this.text = e instanceof ApiError ? e.message : t('error.generic');
			if (!(e instanceof ApiError) || e.code !== 'connection_failed') return;
			// The words of a service go under a line that says what to look at.
			// A sentence of capiflow itself, which is translated, says it all.
			const { problem, message } = e.body.error;
			if (!problem && e.message !== message) return;
			this.text = t('cred.trouble.' + (problem || 'other'));
			this.detail = e.message;
		} finally {
			this.busy = false;
		}
	}
	clear() {
		this.ok = null;
		this.text = this.detail = '';
	}
}
