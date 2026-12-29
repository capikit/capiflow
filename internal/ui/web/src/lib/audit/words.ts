import { known, t } from '#lib/i18n/index.svelte.js';
import type { AuditEvent } from '#lib/types.js';

/** Who did it, for a person to read. */
export function who(e: AuditEvent): string {
	if (e.actor === 'agent') return e.userName ? t('audit.agentFor', { name: e.userName }) : t('Assistant');
	if (e.actor === 'workflow') return t('audit.byWorkflow');
	if (e.actor === 'system') return 'capiflow';
	return e.userName || t('audit.someone');
}

/** What was done, followed by the name of what it was done to. The files that
 *  a step applies make and change things of every kind of a capibox with the
 *  same words; other actions have their own. */
export function what(action: string): string {
	const key = 'audit.' + action;
	if (known(key)) return t(key);
	const [area, kind, did, more] = action.split('.');
	if (area === 'capibox' && !more && known(`audit.${did}`) && known(`kind.${kind}.the`)) return t(`audit.${did}`, { what: t(`kind.${kind}.the`) });
	// One with no words yet still reads as a sentence.
	return t('audit.other', { action: action.replace(/[._]/g, ' ') });
}

/** Extra facts worth reading without opening the details. */
export function facts(e: AuditEvent): string[] {
	const d = e.details ?? {};
	const out: string[] = [];
	if (d.version) out.push(t('version {n}', { n: d.version }));
	if (e.action === 'workspace.rename' && d.from) out.push(t('audit.was', { name: String(d.from) }));
	if (d.role) out.push(t('role.' + d.role));
	if (d.active !== undefined) out.push(d.active ? t('Active') : t('Inactive'));
	if (d.image) out.push(String(d.image));
	if (d.ref) out.push(String(d.ref));
	if (d.file) out.push(String(d.file));
	if (d.command) out.push('$ ' + String(d.command));
	if (d.exitCode !== undefined) out.push(t('exit code {n}', { n: d.exitCode }));
	const ops = Array.isArray(d.ops) ? d.ops.length : d.ops;
	if (typeof ops === 'number') out.push(t(ops === 1 ? '1 change' : '{n} changes', { n: ops }));
	if (d.summary) out.push(String(d.summary));
	if (d.message) out.push(String(d.message));
	if (d.node && e.actor === 'workflow') out.push(t('step {name}', { name: d.node }));
	// A step that did what a person may do by hand says whose place it took.
	if (e.via === 'workflow' && e.userName) out.push(t('audit.as', { name: e.userName }));
	if (Array.isArray(d.answers)) out.push(`${t('ask.answers')}: ${d.answers.map((a) => `${a.step} (${t('ask.answers.' + a.answer)})`).join(', ')}`);
	return out;
}
