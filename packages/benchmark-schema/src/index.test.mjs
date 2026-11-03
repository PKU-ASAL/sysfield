import { test } from "node:test";
import assert from "node:assert/strict";
import { validateRelease } from "./index.mjs";
const empty = () => ({
  schemaVersion: 1,
  benchmarkVersion: "v1",
  releaseId: "test",
  publishedAt: "2026-11-03T00:00:00Z",
  records: [],
});
test("accepts an empty unpublished-result release", () =>
  assert.deepEqual(validateRelease(empty()), empty()));
test("rejects unknown metadata and schema versions", () => {
  assert.throws(() => validateRelease({ ...empty(), schemaVersion: 2 }));
  assert.throws(() => validateRelease({ ...empty(), credential: "private" }));
});
test("rejects invalid metrics and duplicate IDs", () => {
  const record = {
    id: "a",
    agent: "Test agent",
    model: "Test model",
    completionRate: 0.5,
    score: 1,
    durationSeconds: 1,
    tokens: 1,
    costUSD: 0,
  };
  assert.doesNotThrow(() => validateRelease({ ...empty(), records: [record] }));
  assert.throws(() =>
    validateRelease({ ...empty(), records: [record, record] }),
  );
  assert.throws(() =>
    validateRelease({ ...empty(), records: [{ ...record, tokens: NaN }] }),
  );
  assert.throws(() =>
    validateRelease({
      ...empty(),
      records: [{ ...record, completionRate: 2 }],
    }),
  );
});
