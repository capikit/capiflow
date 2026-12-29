import type { CapiboxKind, CapiboxThing, Credential, ParamSpec } from '../types';

// Which fields of a step name something of a capibox.

/** The type of a connection to a capibox. */
export const CAPIBOX = 'capibox';

/** Whether a step names something of a capibox, so it does not work without one. */
export const picks = (specs: ParamSpec[] = []): boolean => specs.some((p) => (p.pick && p.pick !== CAPIBOX) || picks(p.fields));

/** A field that names something of the kind another setting says, now that it is known. */
export const ofKind = (p: ParamSpec, kind: unknown): ParamSpec => (p.pick === 'kind' ? { ...p, pick: String(kind) as CapiboxKind } : p);

/** The capibox a step works on: the one chosen (its id or its name), else the
 *  only one of the workspace; '' when there is none, or none was chosen yet. */
export const boxOf = (chosen: unknown, boxes: Credential[]): string => String(chosen ?? '').trim() || (boxes.length === 1 ? boxes[0].id : '');

/** Each name once, as a list of choices needs it. */
export const once = (list: CapiboxThing[] | null | undefined): CapiboxThing[] => [...new Map((list ?? []).map((x) => [x.name, x])).values()];
