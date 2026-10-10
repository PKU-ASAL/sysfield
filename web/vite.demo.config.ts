import { mergeConfig } from "vite";
import base from "./vite.config";

const demo = "http://127.0.0.1:5181";

export default mergeConfig(base, {
  server: {
    proxy: {
      "^/v1/assignments/[^/]+/observations/export(\\?|$)": demo,
      "^/v1/assignments/[^/]+/observations/stream(\\?|$)": demo,
      "^/auth/(oauth/(login|callback|join)|local/(login|password)|team/(join|logout)|session|select|logout)(\\?|$)":
        demo,
      "/demo": demo,
      "/auth": demo,
      "/v1": demo,
    },
  },
});
