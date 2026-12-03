#!/bin/sh
# Builds the browser-only demo into docs/demo/: the real web app plus
# scripts/demo/demo.js, which answers its API with made-up data.
#
#   sh scripts/demo.sh
set -eu
cd "$(dirname "$0")/.."
LC_ALL=C
export LC_ALL
out=docs/demo
rm -rf "$out" && mkdir -p "$out"
cp -R web/vendor web/avatars web/quota.css web/i18n.js web/cache.js web/quota.js web/icon.svg web/icon-512.png web/apple-touch-icon.png "$out/"
cat web/css/*.css > "$out/app.css"
cp scripts/demo/demo.js scripts/demo/demo-qr.png scripts/demo/bench-pagination.html "$out/"
# Absolute paths assume the hub serves the app at /; Pages serves it at /collie/demo/.
{
  printf '%s\n' '/* Collie — web console + super-agent for herdr. No build step, no framework. */'
  printf '%s\n' '(() => {'
  printf '%s\n' '  "use strict";'
  cat web/js/*.js
  printf '%s\n' '})();'
} | sed -e 's#src="/icon.svg"#src="icon.svg"#g' \
    -e 's#"/icon.svg"#"icon.svg"#g' \
    -e 's#"/avatars/#"avatars/#g' -e 's#"/vendor/#"vendor/#g' -e 's#"/api/qr?text=#"demo-qr.png?text=#g' -e 's#`/api/qr?text=#`demo-qr.png?text=#g' > "$out/app.js"
sed -e 's#href="/#href="#g' -e 's#src="/#src="#g' \
    -e 's#<script src="app.js"></script>#<script src="demo.js"></script>\n<script src="app.js"></script>#' \
    -e 's#<title>Collie</title>#<title>Collie 演示</title>#' \
    -e '/rel="manifest"/d' \
    -e '/href="custom\.css"/d' web/index.html > "$out/index.html"
cat >> "$out/app.css" <<'CSS'

/* demo only */
.demo-badge { position: fixed; right: 12px; bottom: calc(12px + env(safe-area-inset-bottom)); z-index: 999; font: 500 12px/1 var(--sans); padding: 7px 10px; border-radius: 999px; background: var(--fg); color: var(--bg); text-decoration: none; opacity: .85; }
.demo-badge:hover { opacity: 1; }
CSS
echo "built $out"
