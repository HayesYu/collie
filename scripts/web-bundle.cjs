"use strict";

// Shared zero-dependency reader for modular web/js/*.js and web/css/*.css
// sources. Mirrors web/bundle.go and scripts/demo.sh byte-for-byte.
const fs = require("fs");
const path = require("path");

const APP_JS_HEADER =
  "/* Collie — web console + super-agent for herdr. No build step, no framework. */\n(() => {\n  \"use strict\";\n";
const APP_JS_FOOTER = "})();\n";

function sortedByCodePoint(dir, ext) {
  return fs
    .readdirSync(dir)
    .filter((name) => name.endsWith(ext))
    .sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

function readWebAppJS(rootDir = ".") {
  const jsDir = path.join(rootDir, "web", "js");
  const parts = sortedByCodePoint(jsDir, ".js").map((f) =>
    fs.readFileSync(path.join(jsDir, f), "utf8")
  );
  return APP_JS_HEADER + parts.join("") + APP_JS_FOOTER;
}

function readWebAppCSS(rootDir = ".") {
  const cssDir = path.join(rootDir, "web", "css");
  return sortedByCodePoint(cssDir, ".css")
    .map((f) => fs.readFileSync(path.join(cssDir, f), "utf8"))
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
  readWebAppJS,
  readWebAppCSS,
  readWebAsset,
};
