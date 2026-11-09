/** Accept same-origin application destinations only; reject non-application paths. */
export function matchLocation(value: string): string {
  if (!value.startsWith("/") || value.startsWith("//") || value.includes("\\"))
    return "/";
  const url = new URL(value, window.location.origin);
  if (url.origin !== window.location.origin) return "/";
  if (
    url.pathname === "/" ||
    /^\/(admin|campaigns|auth\/continue)(\/|$)/.test(url.pathname)
  )
    return url.pathname + url.search + url.hash;
  return "/";
}
