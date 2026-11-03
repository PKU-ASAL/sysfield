/** Accept same-origin application destinations only; preserve legacy server redirects. */
export function matchLocation(value: string): string {
  if (!value.startsWith("/") || value.startsWith("//") || value.includes("\\"))
    return "/match/";
  const url = new URL(value, window.location.origin);
  if (url.origin !== window.location.origin) return "/match/";
  if (url.pathname === "/match" || url.pathname.startsWith("/match/"))
    return url.pathname + url.search + url.hash;
  if (
    url.pathname === "/" ||
    /^\/(admin|campaigns|auth\/continue)(\/|$)/.test(url.pathname)
  )
    return "/match" + url.pathname + url.search + url.hash;
  return "/match/";
}
