// An app can have an address of its own (shop.example.com) besides
// /apps/<id>. The server then sends the same page with a
// <meta name="capiflow-app"> saying which app lives there, and the router shows
// that app for every address of the name (hooks.ts).
const meta = typeof document === 'undefined' ? null : document.querySelector<HTMLMetaElement>('meta[name="capiflow-app"]');

/** The id of the app whose own address this page was opened at; '' in the panel. */
export const mounted: string = meta?.content ?? '';

/** The page was opened from the home screen, in a window of its own. */
const onHomeScreen = () =>
	typeof window !== 'undefined' && (window.matchMedia('(display-mode: standalone)').matches || (navigator as { standalone?: boolean }).standalone === true);

/** The app has the window to itself, at an address of its own or on a home
 *  screen: the panel, with its editor and its sign-in page, is elsewhere. */
export const alone = !!mounted || onHomeScreen();

/** The page the router should show for an address of the app's own, or
 *  nothing when the address already says it. */
export function mountedRoute(pathname: string, id = mounted): string | undefined {
	const own = '/apps/' + id;
	if (!id || pathname === own || pathname.startsWith(own + '/')) return;
	return [own, ...pathname.split('/').filter(Boolean)].join('/');
}

/** The address of one of an app's pages, as short as where it was opened allows. */
export function appHref(id: string, pagePath = '', at = mounted): string {
	return (at === id ? '' : '/apps/' + id) + (pagePath ? '/' + pagePath : '') || '/';
}
