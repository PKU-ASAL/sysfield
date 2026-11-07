/** Production-artifact preview for cross-application routing tests. Not a deployment server. */
import http from "node:http";
import { readFile, stat } from "node:fs/promises";
import path from "node:path";
const root = path.resolve(import.meta.dirname, "..");
const standaloneBenchmark =
  process.env.SYSFIELD_PREVIEW_BENCHMARK === "standalone";
const port = Number(process.env.SYSFIELD_PREVIEW_PORT || 4188);
const mime = {
  ".html": "text/html",
  ".js": "text/javascript",
  ".css": "text/css",
  ".svg": "image/svg+xml",
  ".woff2": "font/woff2",
  ".json": "application/json",
  ".png": "image/png",
};
http
  .createServer(async (req, res) => {
    const url = new URL(req.url, "http://localhost");
    const redirect = (to) => {
      res.writeHead(302, { Location: to });
      res.end();
    };
    if (url.pathname === "/en") return redirect("/en/" + url.search);
    if (
      url.pathname === "/match" ||
      url.pathname === "/benchmark" ||
      url.pathname === "/en/benchmark"
    )
      return redirect(url.pathname + "/" + url.search);
    if (url.pathname === "/product" || url.pathname === "/product/")
      return redirect("/project" + url.search);
    if (url.pathname === "/competitions") return redirect("/" + url.search);
    if (url.pathname === "/evaluation")
      return redirect("/benchmark/" + url.search);
    if (
      url.pathname === "/auth/continue" ||
      /^\/(admin|campaigns)(\/|$)/.test(url.pathname)
    )
      return redirect("/match" + url.pathname + url.search);
    if (url.pathname === "/" && url.searchParams.has("campaign"))
      return redirect("/match/" + url.search);
    const benchmarkPath = /^\/(en\/)?benchmark(?:\/|$)/.test(url.pathname);
    const app =
      standaloneBenchmark && benchmarkPath
        ? "benchmark"
        : url.pathname.startsWith("/match/")
          ? "match"
          : "website";
    const base = path.join(root, "apps", app, "dist");
    let relative = decodeURIComponent(
      app === "match" ? url.pathname.slice(app.length + 1) : url.pathname,
    );
    if (
      app === "website" &&
      ["/en/", "/benchmark/", "/en/benchmark/"].includes(relative)
    )
      relative = relative.slice(0, -1);
    if (app === "benchmark") {
      if (["/benchmark/", "/en/benchmark/"].includes(relative))
        relative = "/index.html";
      else if (!relative.startsWith("/benchmark/assets/")) {
        res.writeHead(404);
        return res.end();
      }
    }
    let file = path.resolve(base, "." + relative);
    if (!file.startsWith(base + path.sep) && file !== base) {
      res.writeHead(400);
      return res.end();
    }
    try {
      if (!(await stat(file)).isFile()) {
        file = path.join(file, "index.html");
        if (!(await stat(file)).isFile()) throw new Error();
      }
    } catch {
      if (app === "benchmark" || path.extname(relative)) {
        res.writeHead(404);
        return res.end();
      }
      if (app === "website") {
        const html = path.resolve(base, "." + relative + ".html");
        try {
          if (!(await stat(html)).isFile()) throw new Error();
          file = html;
        } catch {
          res.writeHead(404, { "Content-Type": "text/html" });
          return res.end(await readFile(path.join(base, "404.html")));
        }
      } else {
        file = path.join(base, "index.html");
      }
    }
    try {
      const data = await readFile(file);
      res.writeHead(200, {
        "Content-Type": mime[path.extname(file)] || "application/octet-stream",
      });
      res.end(data);
    } catch {
      res.writeHead(404);
      res.end();
    }
  })
  .listen(port, "127.0.0.1");
