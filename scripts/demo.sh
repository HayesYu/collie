#!/bin/sh
# Builds the browser-only demo into docs/demo/: the real web app plus
# scripts/demo/demo.js, which answers its API with made-up data.
#
#   sh scripts/demo.sh
#
# Module concatenation order is read directly from web/bundle.go
# (AppJSFiles / AppCSSFiles) so docs/demo never depends on shell glob sorting.
set -eu
cd "$(dirname "$0")/.."
LC_ALL=C
export LC_ALL

manifest_file="${COLLIE_BUNDLE_MANIFEST:-web/bundle.go}"

read_bundle_manifest() {
  var_name="$1"
  list=$(awk -v var="$var_name" '
    $0 ~ "^var[ \t]+" var "[ \t]*=[ \t]*\\[\\]string\\{" { in_list = 1; next }
    in_list && /^[ \t]*\}/ { exit }
    in_list {
      line = $0
      sub(/\/\/.*/, "", line)
      if (match(line, /"[^"]+"/)) {
        print substr(line, RSTART + 1, RLENGTH - 2)
      }
    }
  ' "$manifest_file")
  if [ -z "$list" ]; then
    printf 'demo.sh: failed to parse %s from %s\n' "$var_name" "$manifest_file" >&2
    exit 1
  fi
  printf '%s\n' "$list"
}

cat_bundle_files() {
  var_name="$1"
  files=$(read_bundle_manifest "$var_name")
  while IFS= read -r rel; do
    [ -n "$rel" ] || continue
    cat "web/$rel"
  done <<EOF
$files
EOF
}

case "${1:-}" in
  --list-js)
    read_bundle_manifest AppJSFiles
    exit 0
    ;;
  --list-css)
    read_bundle_manifest AppCSSFiles
    exit 0
    ;;
  "")
    ;;
  *)
    printf 'usage: sh scripts/demo.sh [--list-js|--list-css]\n' >&2
    exit 2
    ;;
esac

out="${DEMO_OUT_DIR:-docs/demo}"
rm -rf "$out" && mkdir -p "$out"
cp -R web/vendor web/avatars web/quota.css web/share-card.css web/i18n.js web/cache.js web/quota.js web/share-card.js web/icon.svg web/icon-512.png web/apple-touch-icon.png "$out/"
cat_bundle_files AppCSSFiles > "$out/app.css"
cp scripts/demo/demo.js scripts/demo/demo-qr.png scripts/demo/bench-pagination.html "$out/"
# Absolute paths assume the hub serves the app at /; Pages serves it at /collie/demo/.
{
  printf '%s\n' '/* Collie — web console + super-agent for herdr. No build step, no framework. */'
  printf '%s\n' '(() => {'
  printf '%s\n' '  "use strict";'
  cat_bundle_files AppJSFiles
  printf '%s\n' '})();'
} > "$out/.app.raw.js"
sed -e 's#src="/icon.svg"#src="icon.svg"#g' \
    -e 's#"/icon.svg"#"icon.svg"#g' \
    -e 's#"/avatars/#"avatars/#g' -e 's#"/vendor/#"vendor/#g' -e 's#"/api/qr?text=#"demo-qr.png?text=#g' -e 's#`/api/qr?text=#`demo-qr.png?text=#g' "$out/.app.raw.js" > "$out/app.js"
rm -f "$out/.app.raw.js"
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
