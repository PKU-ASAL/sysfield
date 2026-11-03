import { test, expect } from "@playwright/test";
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import ts from "typescript";

const sourceRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../src");

function sourceFile(path: string) {
  return ts.createSourceFile(
    path,
    readFileSync(path, "utf8"),
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TSX,
  );
}

test("admin app shell delegates platform operations to features", () => {
  const violations: string[] = [];
  function visit(node: ts.Node) {
    if (ts.isStringLiteralLike(node) && node.text.includes("/v1/platform/")) {
      violations.push(`platform endpoint: ${node.text}`);
    }
    if (
      ts.isCallExpression(node) &&
      ts.isPropertyAccessExpression(node.expression)
    ) {
      const access = node.expression;
      if (
        ts.isIdentifier(access.expression) &&
        access.expression.text === "adminApi" &&
        access.name.text !== "get"
      ) {
        violations.push(`API mutation: ${access.name.text}`);
      }
    }
    ts.forEachChild(node, visit);
  }
  visit(sourceFile(join(sourceRoot, "app/AdminApp.tsx")));
  expect(violations).toEqual([]);
});

test("feature modules do not depend on the app composition layer", () => {
  const violations: string[] = [];
  function inspect(directory: string) {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const path = join(directory, entry.name);
      if (entry.isDirectory()) {
        inspect(path);
      } else if (/\.tsx?$/.test(entry.name)) {
        function visit(node: ts.Node) {
          if (
            ts.isImportDeclaration(node) &&
            ts.isStringLiteral(node.moduleSpecifier)
          ) {
            const dependency = node.moduleSpecifier.text;
            const target = dependency.startsWith(".")
              ? resolve(dirname(path), dependency)
              : dependency.replace(/^@\//, `${sourceRoot}/`);
            if (target.startsWith(join(sourceRoot, "app") + "/"))
              violations.push(`${path}: ${dependency}`);
          }
          ts.forEachChild(node, visit);
        }
        visit(sourceFile(path));
      }
    }
  }
  inspect(join(sourceRoot, "features"));
  expect(violations).toEqual([]);
});
