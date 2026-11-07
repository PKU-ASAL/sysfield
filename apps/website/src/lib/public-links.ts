import { publicLink } from "@sysfield/site-shell/links";
export const publicOrigins = {
  website: import.meta.env.PUBLIC_WEBSITE_ORIGIN,
  benchmark: import.meta.env.PUBLIC_BENCHMARK_ORIGIN,
  match: import.meta.env.PUBLIC_MATCH_ORIGIN,
};
export const siteLink = (path: string) => publicLink(path, publicOrigins);
