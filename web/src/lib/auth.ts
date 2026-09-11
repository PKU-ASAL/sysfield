const ADMIN_TOKEN_KEY = "cyberfield_admin_token";
const CONTESTANT_TOKEN_KEY = "cyberfield_contestant_token";

export function getAdminToken(): string | null {
  return localStorage.getItem(ADMIN_TOKEN_KEY);
}

export function setAdminToken(token: string) {
  localStorage.setItem(ADMIN_TOKEN_KEY, token);
}

export function clearAdminToken() {
  localStorage.removeItem(ADMIN_TOKEN_KEY);
}

export function getContestantToken(): string | null {
  return localStorage.getItem(CONTESTANT_TOKEN_KEY);
}

export function setContestantToken(token: string) {
  localStorage.setItem(CONTESTANT_TOKEN_KEY, token);
}

export function clearContestantToken() {
  localStorage.removeItem(CONTESTANT_TOKEN_KEY);
}
