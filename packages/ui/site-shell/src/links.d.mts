export type PublicOrigins = Partial<
  Record<"website" | "benchmark" | "match", string>
>;
export function publicLink(path: string, origins?: PublicOrigins): string;
