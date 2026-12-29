import { getContext, setContext } from 'svelte';
import { api } from '#lib/api.js';
import { known, t } from '#lib/i18n/index.svelte.js';
import { wsPath } from '#lib/session.svelte.js';
import type { CapiboxThing, Credential, ParamSpec } from '#lib/types.js';
import { CAPIBOX, once } from './picks.js';

// The fields that name something of a capibox (a container, a job, a build, a
// volume…) offer the names there are. Whoever draws the fields knows which
// capibox it is; the field only asks (CapiboxNames).

const KEY = Symbol('capibox');
/** connection: its id or its name; '' when there is none to ask. */
export const provideCapibox = (connection: () => string) => setContext(KEY, connection);
export const useCapibox = (): (() => string) => getContext<(() => string) | undefined>(KEY) ?? (() => '');

/** The connections of the workspace that lead to a capibox. */
export const boxes = async (): Promise<Credential[]> => (await api.get<Credential[]>(wsPath('/credentials'))).filter((c) => c.type === CAPIBOX);

/** What stands beside a name in the list: "Stopped · 0/1 ready". A state that
 *  says nothing (a volume, a job between two runs) is left out. */
export function about(x: CapiboxThing): string {
	const key = 'capibox.is.' + x.state;
	return [known(key) && t(key), x.summary].filter(Boolean).join(' · ');
}

// The fields of a step ask for the same names at once, and people go from
// step to step: what came is good for a while, and nothing is asked again.
const KEPT = 20_000;
const asked = new Map<string, Promise<CapiboxThing[]>>();

/** The names there are to pick from. None when the capibox does not answer:
 *  the field is then a plain one, and says nothing about it. */
export async function namesOf(pick: NonNullable<ParamSpec['pick']>, connection: string): Promise<CapiboxThing[]> {
	if (pick === CAPIBOX) return boxes().catch(() => []);
	if (!connection) return [];
	const path = wsPath(`/capibox/${pick}?connection=${encodeURIComponent(connection)}`);
	const before = asked.get(path);
	if (before) return before;
	const names = api.get<CapiboxThing[] | null>(path).then(once).catch(() => []);
	asked.set(path, names);
	void names.then((list) => setTimeout(() => asked.delete(path), list.length ? KEPT : 0));
	return names;
}
