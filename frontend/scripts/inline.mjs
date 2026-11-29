import fs from "node:fs";
import path from "node:path";

const distDir = path.resolve("dist");
const indexPath = path.join(distDir, "index.html");
let html = fs.readFileSync(indexPath, "utf8");

html = html.replace(/<link\b([^>]*)>/gi, (match, attrs) => {
  if (!/\brel=["']stylesheet["']/i.test(attrs)) return match;
  const href = attrs.match(/\bhref=["']([^"']+)["']/i)?.[1];
  if (!href) return match;
  const css = fs.readFileSync(path.resolve(distDir, href.replace(/^\.?\//, "")), "utf8");
  return `<style>\n${css}\n</style>`;
});

html = html.replace(/<script\b([^>]*)><\/script>/gi, (match, attrs) => {
  if (!/\btype=["']module["']/i.test(attrs)) return match;
  const src = attrs.match(/\bsrc=["']([^"']+)["']/i)?.[1];
  if (!src) return match;
  const js = fs
    .readFileSync(path.resolve(distDir, src.replace(/^\.?\//, "")), "utf8")
    .replace(/<\/script>/gi, "<\\/script>");
  return `<script type="module">\n${js}\n</script>`;
});

fs.writeFileSync(indexPath, html, "utf8");
fs.rmSync(path.join(distDir, "assets"), { recursive: true, force: true });
fs.writeFileSync(path.join(distDir, ".gitkeep"), "", "utf8");
console.log(`Inlined CSS and JS into ${indexPath} (${Buffer.byteLength(html, "utf8")} bytes)`);
