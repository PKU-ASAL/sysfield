export type Route = { parts: string[]; query: URLSearchParams };

export function route(): Route {
  return { parts: window.location.pathname.split('/').filter(Boolean).map(decodeURIComponent), query: new URLSearchParams(window.location.search) };
}

export function readRoute() {
  const r = route();
  const admin = r.parts[0] === 'admin';
  const campaignAt = r.parts.indexOf('campaigns');
  const campaignId = campaignAt >= 0 ? r.parts[campaignAt + 1] ?? null : r.query.get('campaign');
  return { ...r, campaignId, section: r.parts[admin ? (campaignId ? 3 : 1) : 2] ?? (campaignId ? 'overview' : 'home') };
}

export const navigate = go;

export function go(path: string) {
  window.history.pushState({}, '', path);
  window.dispatchEvent(new PopStateEvent('popstate'));
}

export function adminCampaign(id: string, section = '') { return `/admin/campaigns/${encodeURIComponent(id)}${section ? `/${section}` : ''}`; }
export function contestantCampaign(id: string, section = '') { return `/campaigns/${encodeURIComponent(id)}${section ? `/${section}` : ''}`; }
