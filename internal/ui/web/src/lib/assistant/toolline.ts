// What a call of the assistant was about, in the words the person knows it
// by: the name of a workflow, a table or an app.

const isId = (v: string) => /^[0-9a-f][0-9a-f-]{19,}$/i.test(v);

/** '' when the call names nothing (or only an id, which says nothing to a
 *  person). result is what the call was answered, when it was. */
export function subjectOf(tool: string, input: Record<string, any> = {}, result = ''): string {
	const first = (...from: unknown[]) => {
		const v = from.find((x) => typeof x === 'string' && x.trim() && !isId(x.trim()));
		return typeof v === 'string' ? v.trim() : '';
	};
	switch (tool) {
		case 'get_node_type':
			return [input.types ?? input.type ?? []].flat().join(', ');
		case 'search_node_types':
			return first(input.query) && `“${first(input.query)}”`;
		case 'fetch_url':
			return first(input.url);
		case 'product_docs':
			return first(input.page);
		case 'open_workflow': {
			// The person's name for it is in the answer; the call may have an id.
			let name: unknown;
			try {
				name = JSON.parse(result).name;
			} catch {
				/* no answer yet, or an error */
			}
			return first(name, input.workflow);
		}
		case 'list_executions':
			return first(input.workflow);
		case 'list_capibox':
			return first(input.kind);
		case 'get_app':
			return first(input.app);
		case 'write_site':
			return first(input.name, input.app);
		case 'save_app':
			return first(input.app?.name, input.app?.slug);
		case 'save_app_page':
			return first(input.page?.title, input.page?.path);
	}
	return first(input.name, input.table);
}
