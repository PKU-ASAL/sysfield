import test from "node:test";
import assert from "node:assert/strict";

test("public links preserve language, query and hash with independent origins", async () => {
  const { publicLink } = await import("./links.mjs");
  const origins = {
    website: "https://www.example.com",
    benchmark: "https://bench.example.com/",
    match: "https://match.example.com",
  };
  assert.equal(
    publicLink("/en/benchmark/?x=1#rank", origins),
    "https://bench.example.com/en/benchmark/?x=1#rank",
  );
  assert.equal(
    publicLink("/match/auth/continue?choose=1", origins),
    "https://match.example.com/match/auth/continue?choose=1",
  );
  assert.equal(
    publicLink("/en/project", origins),
    "https://www.example.com/en/project",
  );
  assert.equal(publicLink("/benchmark/"), "/benchmark/");
});

test("origins cannot inject credentials, paths or executable schemes", async () => {
  const { publicLink } = await import("./links.mjs");
  for (const origin of [
    "javascript:alert(1)",
    "//evil.test",
    "https://u:p@site.test",
    "https://site.test/path",
    "https://site.test/?x=1",
  ]) {
    assert.throws(() => publicLink("/benchmark/", { benchmark: origin }));
  }
});
