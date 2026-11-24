import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const excludedDirectories = new Set([
  "node_modules",
  "dist",
  "build",
  "test-results",
  "playwright-report",
]);

function walk(directory) {
  return fs.readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    if (entry.name.startsWith(".") || excludedDirectories.has(entry.name))
      return [];
    const file = path.join(directory, entry.name);
    return entry.isDirectory()
      ? walk(file)
      : file.endsWith(".md")
        ? [file]
        : [];
  });
}

// These records retain their original baseline, including obsolete heading names.
function historical(file) {
  const normalized = file.split(path.sep).join("/");
  return /(?:^|\/)docs\/(?:archive\/|superpowers\/plans\/|reviews\/\d|doc\/|sysbox-cyberfield\/|platform-repair-)/.test(
    normalized,
  );
}

function proseLines(text) {
  let fence;
  return text.split("\n").flatMap((line, index) => {
    const marker = line.match(/^\s{0,3}(`{3,}|~{3,})/);
    if (marker) {
      if (!fence) fence = marker[1];
      else if (marker[1][0] === fence[0] && marker[1].length >= fence.length)
        fence = undefined;
      return [];
    }
    return fence ? [] : [{ line, number: index + 1 }];
  });
}

function headings(text) {
  const ids = new Set();
  const counts = new Map();
  for (const { line } of proseLines(text)) {
    const heading = line.match(/^\s{0,3}#{1,6}\s+(.+?)(?:\s+#+)?\s*$/);
    if (heading) {
      const slug = heading[1]
        .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
        .replace(/<[^>]+>/g, "")
        .toLowerCase()
        .replace(/[^\p{L}\p{N}\p{M}_\s-]/gu, "")
        .replace(/\s/g, "-");
      const count = counts.get(slug) ?? 0;
      ids.add(count ? `${slug}-${count}` : slug);
      counts.set(slug, count + 1);
    }
    for (const match of line.matchAll(/\bid=["']([^"']+)["']/g))
      ids.add(match[1]);
  }
  return ids;
}

/** Check inline Markdown links without fetching external resources or executing examples. */
export function checkMarkdownLinks(files) {
  const issues = [];
  const anchors = new Map();
  for (const file of files) {
    const source = fs.readFileSync(file, "utf8");
    for (const { line, number } of proseLines(source)) {
      for (const match of line.matchAll(
        /!?\[[^\]]*\]\((<[^>]+>|[^)\s]+)(?:\s+["'][^"']*["'])?\)/g,
      )) {
        const raw = match[1].replace(/^<|>$/g, "");
        if (/^(?:[a-z][a-z\d+.-]*:|\/)/i.test(raw)) continue;
        const hash = raw.indexOf("#");
        let target, fragment;
        try {
          target = decodeURIComponent(hash < 0 ? raw : raw.slice(0, hash));
          fragment = hash < 0 ? "" : decodeURIComponent(raw.slice(hash + 1));
        } catch {
          issues.push(`${file}:${number}: invalid link encoding: ${raw}`);
          continue;
        }
        const resolved = target
          ? path.resolve(path.dirname(file), target)
          : path.resolve(file);
        if (!fs.existsSync(resolved)) {
          issues.push(`${file}:${number}: missing path: ${raw}`);
          continue;
        }
        if (!fragment || historical(file) || !resolved.endsWith(".md"))
          continue;
        if (!anchors.has(resolved))
          anchors.set(resolved, headings(fs.readFileSync(resolved, "utf8")));
        if (!anchors.get(resolved).has(fragment))
          issues.push(`${file}:${number}: missing heading: ${raw}`);
      }
    }
  }
  return issues;
}

/** Every page under docs/ and tests/ (except incident records and the template) states its title and a short description. */
export function checkFrontMatter(files) {
  const issues = [];
  for (const file of files) {
    const normalized = file.split(path.sep).join("/");
    if (!/(?:^|\/)(?:docs|tests)\//.test(normalized)) continue;
    if (/(?:^|\/)docs\/project\/incidents\//.test(normalized)) continue;
    if (/(?:^|\/)tests\/(?:e2e\/(?:AGENTS|support)|python|fixtures)/.test(normalized)) continue;
    const match = fs
      .readFileSync(file, "utf8")
      .match(/^---\n([\s\S]*?)\n---\n/);
    const field = (name) =>
      match?.[1].match(new RegExp(`^${name}:\\s*(.+)$`, "m"))?.[1].trim();
    if (!field("title")) issues.push(`${file}: front matter needs a title`);
    const description = field("description");
    if (!description) issues.push(`${file}: front matter needs a description`);
    else if ([...description].length > 80)
      issues.push(`${file}: description longer than 80 characters`);
  }
  return issues;
}

export function checkRepositoryDocs() {
  const files = [
    "README.md",
    "CONTRIBUTING.md",
    "AGENTS.md",
    ...[
      "docs",
      "deploy",
      "tests",
      "integrations",
      "apps",
      ".gitea",
    ].flatMap(walk),
  ];
  const issues = [...checkMarkdownLinks(files), ...checkFrontMatter(files)];
  for (const issue of issues) console.log(issue);
  console.log(
    `${files.length} Markdown files checked; ${issues.length} broken local links or headings`,
  );
  return issues.length === 0;
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  if (!checkRepositoryDocs()) process.exitCode = 1;
}
