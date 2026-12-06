"use strict";

// Shared zero-dependency reader for modular web/js/*.js and web/css/*.css
// sources. Reads AppJSFiles / AppCSSFiles directly from web/bundle.go so the
// Go runtime, scripts/demo.sh, and Node test helpers share one source of truth.
const fs = require("fs");
const path = require("path");

const APP_JS_HEADER =
  "/* Collie — web console + super-agent for herdr. No build step, no framework. */\n(() => {\n  \"use strict\";\n";
const APP_JS_FOOTER = "})();\n";

function readBundleManifest(rootDir, varName) {
  const bundlePath = path.join(rootDir, "web", "bundle.go");
  const src = fs.readFileSync(bundlePath, "utf8");
  const re = new RegExp(`^var\\s+${varName}\\s*=\\s*\\[\\]string\\{([\\s\\S]*?)\\n\\}`, "m");
  const match = src.match(re);
  if (!match) {
    throw new Error(`web-bundle.cjs: failed to parse ${varName} from ${bundlePath}`);
  }
  const files = [];
  for (const rawLine of match[1].split("\n")) {
    const line = rawLine.replace(/\/\/.*$/, "");
    const m = line.match(/"([^"]+)"/);
    if (m) files.push(m[1]);
  }
  if (files.length === 0) {
    throw new Error(`web-bundle.cjs: empty ${varName} in ${bundlePath}`);
  }
  return files;
}

function readWebAppJS(rootDir = ".") {
  const parts = readBundleManifest(rootDir, "AppJSFiles").map((rel) =>
    fs.readFileSync(path.join(rootDir, "web", rel), "utf8")
  );
  return APP_JS_HEADER + parts.join("") + APP_JS_FOOTER;
}

function readWebAppCSS(rootDir = ".") {
  return readBundleManifest(rootDir, "AppCSSFiles")
    .map((rel) => fs.readFileSync(path.join(rootDir, "web", rel), "utf8"))
    .join("");
}

function readWebAsset(filePath) {
  const norm = String(filePath).replace(/\\/g, "/");
  if (norm === "web/app.js" || norm.endsWith("/web/app.js")) {
    return readWebAppJS(path.resolve(path.dirname(filePath), ".."));
  }
  if (norm === "web/app.css" || norm.endsWith("/web/app.css")) {
    return readWebAppCSS(path.resolve(path.dirname(filePath), ".."));
  }
  return fs.readFileSync(filePath, "utf8");
}

module.exports = {
  APP_JS_HEADER,
  APP_JS_FOOTER,
  readBundleManifest,
  readWebAppJS,
  readWebAppCSS,
  readWebAsset,
};
