import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, writeFile, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
test("publishes an immutable release and rejects overwrite without changing the pointer", async () => {
  const dir = await mkdtemp(join(tmpdir(), "sysfield-publish-"));
  try {
    const input = join(dir, "reviewed.json");
    const output = join(dir, "out");
    await writeFile(
      input,
      JSON.stringify({
        schemaVersion: 1,
        benchmarkVersion: "v1",
        releaseId: "test",
        publishedAt: "2026-11-03T00:00:00Z",
        records: [],
      }),
    );
    const run = () =>
      execFileSync(
        process.execPath,
        [
          fileURLToPath(new URL("./publish.mjs", import.meta.url)),
          input,
          output,
        ],
        { stdio: "pipe" },
      );
    run();
    const before = await readFile(join(output, "current.json"), "utf8");
    assert.equal(JSON.parse(before).releaseId, "test");
    assert.throws(run);
    assert.equal(await readFile(join(output, "current.json"), "utf8"), before);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
