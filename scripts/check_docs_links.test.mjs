import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { checkMarkdownLinks } from "./check_docs_links.mjs";

function fixture(t, content) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "sysfield-doc-links-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  for (const [file, text] of Object.entries(content)) {
    fs.mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    fs.writeFileSync(path.join(root, file), text);
  }
  return root;
}

test("checks Unicode heading anchors, encoded filenames and local fragments", (t) => {
  const root = fixture(t, {
    "README.md":
      "# 开始\n[本页](#开始)\n[指南](<docs/使用%20指南.md#数据库与迁移>)\n[repeat](docs/使用%20指南.md#数据库与迁移-1)",
    "docs/使用 指南.md": "# 数据库与迁移\n## 数据库与迁移\n",
  });
  assert.deepEqual(checkMarkdownLinks([path.join(root, "README.md")]), []);
});

test("reports missing files and headings without treating file existence as success", (t) => {
  const root = fixture(t, {
    "README.md":
      "[file](absent.md)\n[section](guide.md#removed)\n[bad](broken%zz.md)",
    "guide.md": "# Current\n",
  });
  const issues = checkMarkdownLinks([path.join(root, "README.md")]);
  assert.equal(issues.length, 3);
  assert.match(issues[0], /missing path/);
  assert.match(issues[1], /missing heading/);
  assert.match(issues[2], /invalid link encoding/);
});

test("ignores example code and external URLs, but checks links after code fences", (t) => {
  const root = fixture(t, {
    "README.md":
      "````md\n[example](absent.md)\n```\n[still example](absent.md)\n````\n[web](https://example.invalid/missing)\n[email](mailto:example@example.invalid)\n[real](missing.md)\n",
  });
  const issues = checkMarkdownLinks([path.join(root, "README.md")]);
  assert.equal(issues.length, 1);
  assert.match(issues[0], /:8: missing path: missing.md/);
});

test("preserves historical anchors while still detecting broken historical paths", (t) => {
  const root = fixture(t, {
    "docs/archive/old.md":
      "[old anchor](../../guide.md#old)\n[missing](../../absent.md)",
    "guide.md": "# Current\n",
  });
  const issues = checkMarkdownLinks([path.join(root, "docs/archive/old.md")]);
  assert.equal(issues.length, 1);
  assert.match(issues[0], /missing path/);
});

test("accepts explicit anchors and headings containing code or links", (t) => {
  const root = fixture(t, {
    "README.md": "[target](guide.md#compat)\n[heading](guide.md#agent-api)\n",
    "guide.md":
      '<a id="compat"></a>\n# `Agent` [API](https://example.invalid)\n',
  });
  assert.deepEqual(checkMarkdownLinks([path.join(root, "README.md")]), []);
});
