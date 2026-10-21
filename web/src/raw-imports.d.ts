// Vite embeds the canonical Python export tool as text for browser download.
declare module "*.py?raw" {
  const source: string;
  export default source;
}
