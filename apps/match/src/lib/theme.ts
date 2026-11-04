export const MATCH_THEME_KEY = "sysfield_match_theme";

export function readMatchTheme(): "light" | "dark" {
  try {
    const current = localStorage.getItem(MATCH_THEME_KEY);
    if (current === "light" || current === "dark") return current;
    const legacy = localStorage.getItem("cyberfield_theme");
    if (legacy === "light" || legacy === "dark") {
      localStorage.setItem(MATCH_THEME_KEY, legacy);
      localStorage.removeItem("cyberfield_theme");
      return legacy;
    }
  } catch {
    /* Storage can be unavailable in restricted browsing contexts. */
  }
  return "dark";
}

export function saveMatchTheme(theme: "light" | "dark") {
  try {
    localStorage.setItem(MATCH_THEME_KEY, theme);
  } catch {
    /* Theme still works in memory. */
  }
}
