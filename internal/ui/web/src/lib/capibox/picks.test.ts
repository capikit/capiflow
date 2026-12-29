// @ts-nocheck: run with `bun test`, whose types svelte-check does not load.
import { describe, expect, test } from 'bun:test';
import { boxOf, ofKind, once, picks } from './picks';

describe('the fields that name something of a capibox', () => {
	test('a step with one needs a capibox, also when it is inside a list', () => {
		expect(picks([{ name: 'job', pick: 'job' }])).toBe(true);
		expect(picks([{ name: 'image' }, { name: 'volumes', fields: [{ name: 'source', pick: 'volume' }] }])).toBe(true);
	});

	test('a step that may use one, or knows nothing of it, does not', () => {
		expect(picks([{ name: 'folder' }, { name: 'capibox', pick: 'capibox' }])).toBe(false);
		expect(picks([])).toBe(false);
		expect(picks(undefined)).toBe(false);
	});

	test('the kind comes from another setting when the field says so', () => {
		expect(ofKind({ name: 'name', pick: 'kind' }, 'volume')).toEqual({ name: 'name', pick: 'volume' });
		const job = { name: 'job', pick: 'job' };
		expect(ofKind(job, 'volume')).toBe(job);
	});

	test('the capibox is the one chosen, else the only one', () => {
		const [office, shop] = [{ id: 'c1', name: 'Office' }, { id: 'c2', name: 'Shop' }];
		expect(boxOf('Shop', [office, shop])).toBe('Shop');
		expect(boxOf(undefined, [office])).toBe('c1');
		expect(boxOf(' ', [office])).toBe('c1');
		expect(boxOf('', [office, shop])).toBe('');
		expect(boxOf('', [])).toBe('');
	});

	test('a name is offered once', () => {
		expect(once([{ name: 'shop', state: 'ready' }, { name: 'api' }, { name: 'shop', state: 'failed' }]).map((x) => x.name)).toEqual(['shop', 'api']);
		expect(once(null)).toEqual([]);
	});
});
