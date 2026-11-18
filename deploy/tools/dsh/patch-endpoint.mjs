// Endpoint compatibility patch for the pinned dsh release.
//
// dsh 0.1.5-rc.3 builds the chat URL as `${connection.baseURL}/chat/completions`
// and the Files API URL as `${this.baseURL}${path}`. Base URLs carrying a path
// or a trailing slash (a self-hosted gateway such as https://host/v1) can end
// up as https://host//v1//chat/completions; gateways that do not collapse the
// double slash answer 405. Normalize the endpoint once when it is resolved so
// both transports use a single slash, and fail the image build if the pinned
// source no longer has the expected shapes.
import fs from 'node:fs';

const path = process.argv[2];
if (!path) throw new Error('usage: patch-endpoint.mjs <llm-deepseek index.js>');
let source = fs.readFileSync(path, 'utf8');

const marker = 'const BASE_URL_ENV = "DEEPSEEK_BASE_URL";';
const helper = `${marker}

/** Collapse duplicate slashes in an endpoint path without touching the scheme. */
function dshNormalizeEndpoint(value) {
	return value.replace(/([^:])\\/{2,}/gu, "$1/").replace(/\\/+$/u, "");
}`;
if (!source.includes('dshNormalizeEndpoint(')) {
	if (!source.includes(marker)) throw new Error('endpoint marker missing from dsh-llm-deepseek');
	source = source.replace(marker, helper);
	const base = 'baseURL: config.baseURL ?? environment?.get(BASE_URL_ENV)?.value ?? "https://api.deepseek.com",';
	if (!source.includes(base)) throw new Error('base URL resolution missing from dsh-llm-deepseek');
	source = source.replace(base, 'baseURL: dshNormalizeEndpoint(config.baseURL ?? environment?.get(BASE_URL_ENV)?.value ?? "https://api.deepseek.com"),');
	const files = 'this.baseURL = options.baseURL.replace(/\\/+$/u, "");';
	if (!source.includes(files)) throw new Error('Files API base URL normalization missing');
	source = source.replace(files, 'this.baseURL = dshNormalizeEndpoint(options.baseURL);');
	fs.writeFileSync(path, source);
}
