import type { Reroute } from '@sveltejs/kit/hooks';
import { mountedRoute } from '#lib/apps/mount.js';

// An app opened at an address of its own keeps that address in the browser;
// only the page the router shows changes.
export const reroute: Reroute = ({ url }) => mountedRoute(url.pathname);
