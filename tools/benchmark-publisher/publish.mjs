/** Offline publication from an explicitly reviewed, public-only JSON release. */
import { readFile, mkdir, writeFile, rename, rm } from "node:fs/promises";
import { resolve, join } from "node:path";
import { randomUUID } from "node:crypto";
import { validateRelease } from "../../packages/benchmark-schema/src/index.mjs";
const [input, output] = process.argv.slice(2);
if (!input || !output)
  throw new Error(
    "Usage: node tools/benchmark-publisher/publish.mjs REVIEWED_PUBLIC_JSON OUTPUT_DIRECTORY",
  );
const release = validateRelease(JSON.parse(await readFile(input, "utf8")));
const directory = resolve(output);
await mkdir(join(directory, "releases"), { recursive: true });
await writeFile(
  join(directory, "releases", release.releaseId + ".json"),
  JSON.stringify(release, null, 2) + "\n",
  { flag: "wx" },
);
const temporary = join(directory, ".current-" + randomUUID() + ".json");
try {
  await writeFile(
    temporary,
    JSON.stringify({
      schemaVersion: 1,
      releaseId: release.releaseId,
      path: "releases/" + release.releaseId + ".json",
    }) + "\n",
    { flag: "wx" },
  );
  await rename(temporary, join(directory, "current.json"));
} finally {
  await rm(temporary, { force: true });
}
