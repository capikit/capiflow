// @ts-nocheck: run with `bun test`, whose types svelte-check does not load.
import { describe, expect, test } from 'bun:test';
import { subjectOf } from './toolline';

const id = '01a2adbc-e8af-7619-89a9-4cc0b1735858';

describe('what a call was about', () => {
	const cases: [string, string, Record<string, any>, string, string?][] = [
		['a new workflow', 'create_workflow', { name: 'Weekly news' }, 'Weekly news'],
		['a workflow opened by its name', 'open_workflow', { workflow: 'news' }, 'news'],
		['one opened by its id', 'open_workflow', { workflow: id }, 'Weekly news', '{"name":"Weekly news"}'],
		['one that was not found', 'open_workflow', { workflow: id }, '', 'no single workflow is called…'],
		['the runs of a workflow', 'list_executions', { workflow: id }, ''],
		['the things of a capibox', 'list_capibox', { connection: 'Office', kind: 'container' }, 'container'],
		['a table', 'query_table', { name: 'orders', limit: 5 }, 'orders'],
		['an app', 'save_app', { app: { name: 'Shop', slug: 'shop' } }, 'Shop'],
		['an app that keeps its name', 'save_app', { app: { slug: 'shop' } }, 'shop'],
		['an app read by its id', 'get_app', { app: id }, ''],
		['a page', 'save_app_page', { app: 'shop', page: { title: 'Prices', path: 'prices' } }, 'Prices'],
		['a site', 'write_site', { name: 'Handbook', language: 'es' }, 'Handbook'],
		['a site in an app', 'write_site', { app: 'docs', language: 'es' }, 'docs'],
		['step types', 'get_node_type', { types: ['core.set', 'http.request'] }, 'core.set, http.request'],
		['one step type', 'get_node_type', { type: 'core.set' }, 'core.set'],
		['a search', 'search_node_types', { query: 'send mail' }, '“send mail”'],
		['a page of the web', 'fetch_url', { url: 'https://example.com' }, 'https://example.com'],
		['a page of the documentation', 'product_docs', { page: 'cli' }, 'cli'],
		['a list', 'list_tables', {}, ''],
		['nothing to go by', 'open_workflow', {}, ''],
		['an input of another shape', 'save_app', { app: 'text' }, '']
	];
	for (const [what, tool, input, want, result] of cases)
		test(what, () => expect(subjectOf(tool, input, result)).toBe(want));
	test('no input at all', () => expect(subjectOf('list_apps')).toBe(''));
});
