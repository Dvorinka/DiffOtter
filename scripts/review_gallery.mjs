#!/usr/bin/env node
// Renders the local synthetic GitHub review gallery from the publish goldens.
// Usage: node scripts/review_gallery.mjs <goldens-dir> <out-dir>
import fs from "node:fs";
import path from "node:path";

const ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
const GOLDENS = path.resolve(process.argv[2] || path.join(ROOT, "internal/publish/testdata/goldens"));
const OUT = path.resolve(process.argv[3] || path.join(ROOT, ".cache/review-gallery"));
const SCENARIOS = [
  { key: "clean", label: "Clean" },
  { key: "actionable", label: "Actionable findings" },
  { key: "partial", label: "Partial coverage" },
  { key: "large", label: "Large review" },
];
const SYNTHETIC_BASE = "https://static.diffotter.example/review/";

fs.mkdirSync(path.join(OUT, "assets"), { recursive: true });
for (const name of ["review-hero-light.png", "review-hero-dark.png", "diffotter-review-hero-light.svg", "diffotter-review-hero-dark.svg"]) {
  fs.copyFileSync(path.join(ROOT, "assets/review", name), path.join(OUT, "assets", name));
}

function escapeHtml(s) {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function escapeAttr(s) {
  return escapeHtml(s).replace(/"/g, "&quot;");
}

function inlineMarkdown(raw) {
  const tokens = [];
  let text = raw.replace(/(`+)([\s\S]*?)\1/g, (_, _fence, inner) => {
    let content = inner;
    if (content.startsWith(" ") && content.endsWith(" ") && content.trim() !== "") {
      content = content.slice(1, -1);
    }
    const id = tokens.length;
    tokens.push(`<code>${escapeHtml(content)}</code>`);
    return `\u0000${id}\u0000`;
  });
  text = text.replace(/\[([^\]]+)\]\(<([^>]+)>\)/g, (_, label, href) => {
    const id = tokens.length;
    tokens.push(`<a href="${escapeAttr(href.replace(SYNTHETIC_BASE, "assets/"))}">${inlineMarkdown(label)}</a>`);
    return `\u0000${id}\u0000`;
  });
  // Values from the renderer are already entity-escaped; only raw angle
  // brackets that could form tags need neutralizing before adding our tags.
  text = text.replace(/</g, "&lt;").replace(/>/g, "&gt;");
  text = text.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
  text = text.replace(/(^|[^\w])\*([^*]+)\*(?!\w)/g, "$1<em>$2</em>");
  text = text.replace(/~~([^~]+)~~/g, "<del>$1</del>");
  text = text.replace(/\u0000(\d+)\u0000/g, (_, id) => tokens[Number(id)]);
  return text;
}

function splitTableRow(line) {
  let trimmed = line.trim();
  if (trimmed.startsWith("|")) trimmed = trimmed.slice(1);
  if (trimmed.endsWith("|") && !trimmed.endsWith("\\|")) trimmed = trimmed.slice(0, -1);
  const cells = [];
  let cur = "";
  let inCode = false;
  for (let i = 0; i < trimmed.length; i++) {
    const ch = trimmed[i];
    if (ch === "`") {
      inCode = !inCode;
      cur += ch;
      continue;
    }
    if (ch === "\\" && i + 1 < trimmed.length && trimmed[i + 1] === "|") {
      cur += "\\|";
      i++;
      continue;
    }
    if (ch === "|" && !inCode) {
      cells.push(cur.trim());
      cur = "";
      continue;
    }
    cur += ch;
  }
  cells.push(cur.trim());
  return cells;
}

function startsBlock(line) {
  return (
    /^#{2,3} /.test(line) ||
    /^\|/.test(line) ||
    /^>/.test(line) ||
    /^- /.test(line) ||
    /^```/.test(line) ||
    /^<details/i.test(line) ||
    /^<\/details/i.test(line) ||
    /^<summary/i.test(line) ||
    /^<img/i.test(line)
  );
}

function renderMarkdown(md) {
  const lines = md.replace(/\s+$/, "").split(/\r?\n/);
  const out = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (line.trim() === "") {
      i++;
      continue;
    }
    if (/^<!--[\s\S]*-->\s*$/.test(line.trim())) {
      i++;
      continue;
    }
    if (/^<img/i.test(line) || /^<\/?details/i.test(line) || /^<summary/i.test(line)) {
      if (/^<img/i.test(line)) {
        out.push(line.replace(/src="([^"]+)"/g, (_, src) => {
          const clean = src.replace(SYNTHETIC_BASE, "assets/");
          return `src="${clean}"`;
        }));
      } else {
        out.push(line);
      }
      i++;
      continue;
    }
    if (/^```/.test(line)) {
      const opener = line.trim();
      i++;
      const body = [];
      while (i < lines.length && !/^```/.test(lines[i].trim())) {
        body.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      const lang = opener.slice(3).trim() || "text";
      out.push(`<pre><code class="language-${escapeAttr(lang)}">${escapeHtml(body.join("\n"))}</code></pre>`);
      continue;
    }
    let m = /^(#{2,3}) (.*)$/.exec(line);
    if (m) {
      const level = m[1].length;
      out.push(`<h${level}>${inlineMarkdown(m[2])}</h${level}>`);
      i++;
      continue;
    }
    if (/^\|/.test(line) && i + 1 < lines.length && /^\|[\s:|-]+\|?\s*$/.test(lines[i + 1])) {
      const header = splitTableRow(line);
      i += 2;
      const rows = [];
      while (i < lines.length && /^\|/.test(lines[i])) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      let table = "<div class=\"table-wrap\"><table><thead><tr>";
      for (const cell of header) table += `<th>${inlineMarkdown(cell)}</th>`;
      table += "</tr></thead><tbody>";
      for (const row of rows) {
        table += "<tr>";
        row.forEach((cell, idx) => {
          table += `<td data-label="${escapeAttr(header[idx] || "")}">${inlineMarkdown(cell)}</td>`;
        });
        table += "</tr>";
      }
      table += "</tbody></table></div>";
      out.push(table);
      continue;
    }
    if (/^>/.test(line)) {
      const quote = [];
      while (i < lines.length && /^>/.test(lines[i])) {
        quote.push(lines[i]);
        i++;
      }
      const items = quote.filter((q) => /^> - /.test(q)).map((q) => inlineMarkdown(q.replace(/^> - /, "")));
      const paras = quote.filter((q) => !/^> - /.test(q)).map((q) => inlineMarkdown(q.replace(/^> ?/, "")));
      let html = "<blockquote>";
      for (const p of paras) html += `<p>${p}</p>`;
      if (items.length) html += `<ul>${items.map((it) => `<li>${it}</li>`).join("")}</ul>`;
      html += "</blockquote>";
      out.push(html);
      continue;
    }
    if (/^- /.test(line)) {
      let html = "<ul>";
      while (i < lines.length && /^- /.test(lines[i])) {
        html += `<li>${inlineMarkdown(lines[i].slice(2))}</li>`;
        i++;
      }
      html += "</ul>";
      out.push(html);
      continue;
    }
    const para = [];
    while (i < lines.length && lines[i].trim() !== "" && !startsBlock(lines[i])) {
      para.push(inlineMarkdown(lines[i]));
      i++;
    }
    if (para.length === 0) {
      // Never loop forever on an unrecognized line.
      out.push(`<p>${inlineMarkdown(line)}</p>`);
      i++;
    } else {
      out.push(`<p>${para.join("<br>")}</p>`);
    }
  }
  return out.join("\n");
}

function commentCard(comment) {
  return `<article class="inline-comment" data-path="${escapeAttr(comment.path)}" data-line="${comment.line}" data-side="${escapeAttr(comment.side || "")}">
    <header><code>${escapeHtml(comment.path)}:${comment.line}</code><span>${escapeHtml(comment.side || "")} side</span></header>
    <div class="md">${renderMarkdown(comment.body)}</div>
  </article>`;
}

function renderPage(theme) {
  const cards = [];
  for (const sc of SCENARIOS) {
    const off = fs.readFileSync(path.join(GOLDENS, `${sc.key}.md`), "utf8");
    const on = fs.readFileSync(path.join(GOLDENS, `${sc.key}.image-on.md`), "utf8");
    const comments = JSON.parse(fs.readFileSync(path.join(GOLDENS, `${sc.key}.comments.json`), "utf8")) || [];
    const commentBlock = comments.length
      ? `<details class="inline-comments"><summary>Inline review comments (${comments.length})</summary>${comments.map(commentCard).join("")}</details>`
      : `<p class="no-comments">No inline comments for this example.</p>`;
    cards.push(`<section class="scenario" id="${sc.key}" data-scenario="${sc.key}">
      <h2>${sc.label}</h2>
      <div class="pair">
        <article class="cell">
          <div class="label"><span class="chip">Images on</span><span>operator asset URL configured</span></div>
          <div class="review-card md theme-${theme}" data-mode="images-on">${renderMarkdown(on)}</div>
        </article>
        <article class="cell">
          <div class="label"><span class="chip">Images off</span><span>text and native GFM only</span></div>
          <div class="review-card md theme-${theme}" data-mode="images-off">${renderMarkdown(off)}</div>
        </article>
      </div>
      <div class="comments">${commentBlock}</div>
    </section>`);
  }
  return `<!doctype html>
<html lang="en" data-theme="${theme}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>DiffOtter GitHub review gallery (${theme}, synthetic)</title>
<style>${CSS}</style>
</head>
<body class="theme-${theme}">
<header class="page-head">
  <div class="brand"><img src="assets/review-hero-${theme}.png" alt="" width="180"></div>
  <div>
    <h1>DiffOtter GitHub review presentation gallery</h1>
    <p>Synthetic fixtures rendered locally from the actual <code>internal/publish</code> renderer goldens. No live posting, no real repository data.</p>
    <p class="mode">Theme: ${theme}. Each example appears twice: with the optional operator-hosted hero artwork and with images disabled.</p>
  </div>
</header>
<main>${cards.join("\n")}</main>
<footer>Synthetic examples only. GitHub output uses native GFM, tables, code blocks, and details/summary. Dashboard preview keeps the exact same body bytes.</footer>
<script>
(() => {
  const params = new URLSearchParams(location.search);
  const scenario = params.get("scenario");
  if (scenario) {
    document.querySelectorAll(".scenario").forEach((el) => {
      if (el.dataset.scenario !== scenario) el.style.display = "none";
    });
  }
  const check = () => {
    document.documentElement.dataset.layoutOverflow = String(document.documentElement.scrollWidth > window.innerWidth);
  };
  check();
  window.addEventListener("load", check);
})();
</script>
</body>
</html>
`;
}

const CSS = `
:root{color-scheme:light}
*{box-sizing:border-box}
html,body{margin:0;padding:0}
body{font:14px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;background:#f3f3ee;color:#1f2328;padding:24px}
body.theme-dark{background:#0d0f0b;color:#e6edf3}
.page-head{max-width:1480px;margin:0 auto 28px;display:flex;gap:20px;align-items:center;flex-wrap:wrap}
.page-head .brand img{width:180px;height:40px;display:block;border-radius:8px}
.page-head h1{font-size:22px;letter-spacing:-.4px;margin:0 0 6px}
.page-head p{margin:2px 0;color:#57606a;font-size:13px}
.theme-dark .page-head p{color:#8b949e}
main{max-width:1480px;margin:0 auto}
.scenario{margin:0 0 36px;padding:0 0 24px;border-bottom:1px solid #d0d7de}
.theme-dark .scenario{border-color:#30363d}
.scenario>h2{font-size:18px;margin:0 0 12px;letter-spacing:-.2px}
.pair{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:18px}
.cell{min-width:0}
.label{display:flex;align-items:center;gap:8px;margin:0 0 6px;font-size:12px;color:#57606a}
.theme-dark .label{color:#8b949e}
.chip{display:inline-block;border:1px solid #d0d7de;border-radius:99px;padding:2px 8px;font-size:11px;color:#1f2328;background:#fff}
.theme-dark .chip{border-color:#30363d;background:#161b22;color:#e6edf3}
.review-card{background:#fff;border:1px solid #d0d7de;border-radius:10px;padding:18px 20px;min-width:0;overflow-wrap:anywhere}
.theme-dark .review-card{background:#161b22;border-color:#30363d}
.review-card img{max-width:100%;height:auto;display:block;margin:0 0 12px}
.review-card:not(.theme-dark) img[src$="#gh-dark-mode-only"]{display:none}
.review-card.theme-dark img[src$="#gh-light-mode-only"]{display:none}
.md h2{font-size:20px;line-height:1.25;letter-spacing:-.4px;margin:0 0 8px;border:0;padding:0}
.md h3{font-size:15px;margin:18px 0 6px}
.md p{margin:8px 0}
.md code{font:12px/1.55 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;background:#f6f8fa;border-radius:5px;padding:1px 4px;overflow-wrap:anywhere}
.md.theme-dark code{background:#0d1117}
.md pre{background:#f6f8fa;border-radius:7px;padding:10px 12px;overflow:auto;max-width:100%}
.md.theme-dark pre{background:#0d1117}
.md pre code{background:none;padding:0;white-space:pre-wrap;word-break:break-word}
.md blockquote{margin:10px 0;padding:8px 12px;border-left:3px solid #d7941c;background:#fbf7ec;border-radius:0 6px 6px 0}
.md.theme-dark blockquote{background:#211c11}
.md blockquote p{margin:4px 0}
.md ul{margin:6px 0;padding-left:20px}
.md li{margin:3px 0}
.md a{color:#0969da;text-decoration:none}
.md.theme-dark a{color:#58a6ff}
.md a:hover{text-decoration:underline}
.md details{border:1px solid #d0d7de;border-radius:8px;padding:8px 10px;margin:10px 0;background:#fafbfc}
.md.theme-dark details{border-color:#30363d;background:#11151c}
.md details summary{cursor:pointer;font-weight:600}
.md details[open] summary{margin-bottom:6px}
.table-wrap{max-width:100%;overflow-x:auto;margin:10px 0}
.md table{border-collapse:collapse;width:100%;font-size:13px}
.md th,.md td{border:1px solid #d0d7de;padding:6px 8px;text-align:left;vertical-align:top;overflow-wrap:anywhere;word-break:break-word}
.md.theme-dark th,.md.theme-dark td{border-color:#30363d}
.md th{background:#f6f8fa;font-weight:600}
.md.theme-dark th{background:#0d1117}
.inline-comments{margin-top:10px;border:1px solid #d0d7de;border-radius:8px;padding:8px 10px;background:#fafbfc}
.theme-dark .inline-comments{border-color:#30363d;background:#11151c}
.inline-comments summary{cursor:pointer;font-weight:600;font-size:13px}
.inline-comment{margin:10px 0;padding:10px 12px;border:1px solid #d0d7de;border-radius:8px;background:#fff;overflow-wrap:anywhere}
.theme-dark .inline-comment{border-color:#30363d;background:#161b22}
.inline-comment header{display:flex;gap:8px;align-items:center;font-size:12px;color:#57606a}
.theme-dark .inline-comment header{color:#8b949e}
.inline-comment header code{font:12px ui-monospace,Menlo,Consolas,monospace}
.no-comments{font-size:12px;color:#57606a;margin:8px 0 0}
.theme-dark .no-comments{color:#8b949e}
footer{max-width:1480px;margin:24px auto;font-size:12px;color:#57606a}
.theme-dark footer{color:#8b949e}
@media (max-width:900px){.pair{grid-template-columns:1fr}body{padding:14px}.review-card{padding:14px}.page-head h1{font-size:19px}}
@media (max-width:520px){
  .table-wrap{overflow:visible}
  .md table,.md thead,.md tbody,.md tr,.md td{display:block;width:100%}
  .md thead{display:none}
  .md tr{border:1px solid #d0d7de;border-radius:7px;margin:0 0 8px;padding:3px 6px;background:#fff}
  .md.theme-dark tr{border-color:#30363d;background:#161b22}
  .md td{border:0;padding:4px 3px;font-size:12px}
  .md td:before{content:attr(data-label);display:block;font-size:10px;font-weight:600;color:#57606a}
  .md.theme-dark td:before{color:#8b949e}
}
@media (max-width:420px){body{padding:10px}.review-card{padding:12px}.md h2{font-size:18px}.md table{font-size:12px}}
`;

fs.writeFileSync(path.join(OUT, "review-gallery-light.html"), renderPage("light"));
fs.writeFileSync(path.join(OUT, "review-gallery-dark.html"), renderPage("dark"));
fs.writeFileSync(path.join(OUT, "index.html"), `<!doctype html><meta charset="utf-8"><title>DiffOtter review gallery</title><p>Local synthetic gallery: <a href="review-gallery-light.html">light</a> or <a href="review-gallery-dark.html">dark</a>.</p>\n`);
console.log(`review_gallery: wrote light/dark gallery to ${OUT}`);
