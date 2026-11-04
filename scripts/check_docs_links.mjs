import fs from "node:fs";
import path from "node:path";

function walk(directory) {
  return fs.readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    if (
      entry.name.startsWith(".") ||
      ["node_modules", "dist", "test-results", "playwright-report"].includes(
        entry.name,
      )
    )
      return [];
    const file = path.join(directory, entry.name);
    return entry.isDirectory()
      ? walk(file)
      : file.endsWith(".md")
        ? [file]
        : [];
  });
}

const files = [
  "README.md",
  "AGENTS.md",
  ...walk("docs"),
  ...walk("deploy").filter((file) => !file.includes("/.")),
  ...walk("tests/e2e"),
  ...walk("integrations"),
  ...walk("apps"),
  ...walk("packages"),
  ...walk("tools"),
];
const missing = [];
for (const file of files) {
  const lines = fs.readFileSync(file, "utf8").split("\n");
  let fenced = false;
  for (const [index, line] of lines.entries()) {
    if (/^\s*(```|~~~)/.test(line)) {
      fenced = !fenced;
      continue;
    }
    if (fenced) continue;
    for (const match of line.matchAll(/!?\[[^\]]*\]\((<[^>]+>|[^)\s]+)\)/g)) {
      const raw = match[1].replace(/^<|>$/g, "");
      if (/^(https?:|mailto:|#|\/)/.test(raw)) continue;
      const target = raw.split("#", 1)[0];
      if (!target) continue;
      const resolved = path.normalize(path.join(path.dirname(file), target));
      if (!fs.existsSync(resolved))
        missing.push(`${file}:${index + 1}: ${raw}`);
    }
  }
}
for (const item of missing) console.log(item);
console.log(
  `${files.length} Markdown files checked; ${missing.length} missing local links`,
);
if (missing.length) process.exitCode = 1;
