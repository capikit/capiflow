// @ts-nocheck: run with `bun test`, whose types svelte-check does not load.
import { describe, expect, test } from 'bun:test';
import type { AuditEvent } from '#lib/types.js';

// The language shown is kept in a rune, which only the Svelte compiler knows:
// here it is a plain value, in English.
globalThis.$state = Object.assign((v: unknown) => v, { raw: (v: unknown) => v });
const { i18n } = await import('#lib/i18n/index.svelte.js');
i18n.locale = 'en';
const { facts, what, who } = await import('./words');

const event = (e: Partial<AuditEvent>): AuditEvent => ({ id: '1', workspaceId: 'w', actor: 'user', action: 'app.update', createdAt: '2026-01-02T03:04:05Z', ...e });

describe('what happened, in words', () => {
	test('an action has words of its own', () => {
		expect(what('app.address')).toBe('changed the address of app');
		expect(what('capibox.container.restart')).toBe('restarted the container');
		expect(what('capibox.job.run')).toBe('ran the job');
	});

	test('files make and change every kind of a capibox with the same words', () => {
		expect(what('capibox.container.created')).toBe('created the container');
		expect(what('capibox.registry.updated')).toBe('changed the registry login');
		expect(what('capibox.addresses.updated')).toBe('changed the addresses list');
	});

	test('one nobody wrote words for still reads as a sentence', () => {
		expect(what('capibox.container.fly')).toBe('did “capibox container fly” on');
		expect(what('capibox.kite.created')).toBe('did “capibox kite created” on');
	});

	test('who did it', () => {
		expect(who(event({ userName: 'Ana' }))).toBe('Ana');
		expect(who(event({}))).toBe('Someone');
		expect(who(event({ actor: 'system' }))).toBe('capiflow');
		expect(who(event({ actor: 'workflow', userName: 'Ana' }))).toBe('A workflow');
		expect(who(event({ actor: 'agent' }))).toBe('Assistant');
	});

	test('the facts beside it', () => {
		expect(facts(event({ actor: 'workflow', details: { file: 'deploy/shop.yaml', node: 'Apply files', mode: 'manual' } }))).toEqual(['deploy/shop.yaml', 'step Apply files']);
		expect(facts(event({ details: { ref: 'main', volume: 'code' } }))).toEqual(['main']);
		expect(facts(event({ details: { command: 'uptime', exitCode: 0 } }))).toEqual(['$ uptime', 'exit code 0']);
		expect(facts(event({ details: { ops: 1 } }))).toEqual(['1 change']);
		expect(facts(event({ details: { ops: [{}, {}] } }))).toEqual(['2 changes']);
		expect(facts(event({ via: 'workflow', userName: 'Ana' }))).toEqual(['on behalf of Ana']);
		expect(facts(event({}))).toEqual([]);
	});
});
