// @ts-nocheck: run with `bun test`, whose types svelte-check does not load.
import { test, expect } from 'bun:test';
import { appHref, mountedRoute } from './mount';

test('an app has every address of its own name', () => {
	const at = (path: string) => mountedRoute(path, 'a1');
	expect(at('/')).toBe('/apps/a1');
	expect(at('/prices/')).toBe('/apps/a1/prices');
	expect(at('/card%C3%A1pio')).toBe('/apps/a1/card%C3%A1pio');
	// A page of the panel, or of another app, is not there.
	expect([at('/data'), at('/apps/b2')]).toEqual(['/apps/a1/data', '/apps/a1/apps/b2']);
	// The address it has in the panel works there too.
	expect([at('/apps/a1'), at('/apps/a1/prices')]).toEqual([undefined, undefined]);
	expect([appHref('a1', '', 'a1'), appHref('a1', 'prices', 'a1'), appHref('b2', '', 'a1')]).toEqual(['/', '/prices', '/apps/b2']);
});

test('the panel has its own addresses', () => {
	expect(mountedRoute('/data', '')).toBeUndefined();
	expect([appHref('a1', '', ''), appHref('a1', 'prices', '')]).toEqual(['/apps/a1', '/apps/a1/prices']);
});
