import { createContext, useCallback, useContext, type ReactNode } from "react";
import english from "./en.json";
export type Locale = "zh" | "en";
const LocaleContext = createContext<Locale>("zh");
const messages: Record<string, string> = english;
const normalize = (text: string) => text.replace(/\s+/g, " ").trim();
const keys = Object.keys(messages).sort((a, b) => b.length - a.length);
const escaped = keys.map((key) => key.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
const fragments = new RegExp(escaped.join("|"), "g");
export function translate(text: string, locale: Locale): string {
  if (locale === "zh") return text;
  const normalized = normalize(text);
  return (
    messages[normalized] ?? text.replace(fragments, (key) => messages[key])
  );
}
export function LocaleProvider({
  locale,
  children,
}: {
  locale: Locale;
  children: ReactNode;
}) {
  return (
    <LocaleContext.Provider value={locale}>{children}</LocaleContext.Provider>
  );
}
export function useTranslation() {
  const locale = useContext(LocaleContext);
  const t = useCallback(
    (text: string, context?: string) =>
      locale === "en" && context && messages[context]
        ? messages[context]
        : translate(text, locale),
    [locale],
  );
  const text = (value: ReactNode): ReactNode =>
    typeof value === "string" ? t(value) : value;
  return { t, text, locale };
}
