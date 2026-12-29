/** The name of a site in what somebody typed or pasted: "https://Shop.example.com/menu" is shop.example.com. */
export const hostIn = (text: string): string =>
	text
		.trim()
		.toLowerCase()
		.replace(/^[a-z][a-z0-9+.-]*:\/\//, '')
		.replace(/[/?#].*$/, '')
		.replace(/\.$/, '');
