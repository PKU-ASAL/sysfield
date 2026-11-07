/** Keep all authenticated proxy rules identical to the existing merged entry. */
import { readFileSync } from "node:fs";
const source = readFileSync(new URL("./nginx.conf", import.meta.url), "utf8");
const start = source.indexOf("    # Static website");
const end = source.indexOf("    # sysfield 纯 JSON API");
if (start < 0 || end <= start)
  throw new Error("Canonical nginx section boundaries changed");
const routes = `    location = / { return 302 /match/$is_args$args; }
    location = /match { return 308 /match/$is_args$args; }
    location /match/ { try_files $uri $uri/ /match/index.html; }
    location ~ ^/match/assets/ { try_files $uri =404; }
    location = /auth/continue { return 302 /match/auth/continue$is_args$args; }
    location ~ ^/(admin|campaigns)(/|$) { return 302 /match$request_uri; }
    location / { default_type text/plain; return 404 "Not found\\n"; }

`;
process.stdout.write(source.slice(0, start) + routes + source.slice(end));
