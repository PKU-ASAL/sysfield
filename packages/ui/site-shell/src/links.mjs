/** Resolve public navigation only; never use this for authenticated API requests. */
export function publicLink(path, origins = {}) {
  const app = /^\/(en\/)?benchmark(?:\/|\?|#|$)/.test(path)
    ? "benchmark"
    : /^\/match(?:\/|\?|#|$)/.test(path)
      ? "match"
      : "website";
  const origin = origins[app];
  if (!origin) return path;
  const url = new URL(origin);
  if (
    !["http:", "https:"].includes(url.protocol) ||
    url.username ||
    url.password ||
    url.pathname !== "/" ||
    url.search ||
    url.hash
  ) {
    throw new Error(
      `Invalid public ${app} origin: expected an HTTP(S) origin without credentials or path`,
    );
  }
  return url.origin + path;
}
