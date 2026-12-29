// @ts-nocheck: run with `bun test`, whose types svelte-check does not load.
import { expect, test } from 'bun:test';
import { hostIn } from './host';

test('the name of a site is taken from what was typed or pasted', () => {
	expect(hostIn('shop.example.com')).toBe('shop.example.com');
	expect(hostIn('  https://Shop.Example.com/menu?table=4#top ')).toBe('shop.example.com');
	expect(hostIn('http://shop.example.com.')).toBe('shop.example.com');
	expect(hostIn('shop.example.com/')).toBe('shop.example.com');
	expect(hostIn('   ')).toBe('');
});
test('what is wrong in it stays, for the server to say so', () => {
	expect(hostIn('shop.example.com:8080')).toBe('shop.example.com:8080');
	expect(hostIn('my shop')).toBe('my shop');
});
