#!/usr/bin/env node
// Renders the local synthetic GitHub review gallery from the publish goldens.
// Usage: node scripts/review_gallery.mjs <goldens-dir> <out-dir>
import fs from "node:fs";
import path from "node:path";

const ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
const GOLDENS = path.resolve(process.argv[2] || path.join(ROOT, "internal/publish/testdata/goldens"));
const OUT = path.resolve(process.argv[3] || path.join(ROOT, ".cache/review-gallery"));
const SCENARIOS = [
  { key: "fixable", label: "One-click fixes" },
  { key: "clean", label: "Clean" },
  { key: "actionable", label: "Needs attention" },
  { key: "partial", label: "Partial coverage" },
  { key: "large", label: "Large review" },
];

fs.mkdirSync(OUT, { recursive: true });

// Assets are inlined so the page is one portable file.
function assetUri(url) {
  const name = url.split("/review/")[1];
  const type = name.endsWith(".svg") ? "svg+xml" : "png";
  return `data:image/${type};base64,${fs.readFileSync(path.join(ROOT, "assets/review", name)).toString("base64")}`;
}

function escapeHtml(s) {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function escapeAttr(s) {
  return escapeHtml(s).replace(/"/g, "&quot;");
}

function inlineMarkdown(raw) {
  const tokens = [];
  // The renderer's own images: severity marks and linked ribbon segments.
  raw = raw.replace(/(<a href="[^"]*">)?<img src="([^"]+)"([^<>]*)>(<\/a>)?/g, (_, open = "", src, rest, close = "") => {
    tokens.push(`${open}<img src="${assetUri(src)}"${rest}>${close}`);
    return `\u0000${tokens.length - 1}\u0000`;
  });
  let text = raw.replace(/(`+)([\s\S]*?)\1/g, (_, _fence, inner) => {
    let content = inner;
    if (content.startsWith(" ") && content.endsWith(" ") && content.trim() !== "") {
      content = content.slice(1, -1);
    }
    const id = tokens.length;
    tokens.push(`<code>${escapeHtml(content)}</code>`);
    return `\u0000${id}\u0000`;
  });
  text = text.replace(/(?<!\\)\[([^\]]+)\]\(<([^>]+)>\)/g, (_, label, href) => {
    const id = tokens.length;
    tokens.push(`<a href="${escapeAttr(href)}">${escapeHtml(label)}</a>`);
    return `\u0000${id}\u0000`;
  });
  // Values from the renderer are already entity-escaped; only raw angle
  // brackets that could form tags need neutralizing before adding our tags.
  text = text.replace(/</g, "&lt;").replace(/>/g, "&gt;");
  text = text.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
  text = text.replace(/(^|[^\w])\*([^*]+)\*(?!\w)/g, "$1<em>$2</em>");
  text = text.replace(/~~([^~]+)~~/g, "<del>$1</del>");
  text = text.replace(/\\([\\`*_[\]|~!])/g, "$1");
  // Links can hold code tokens, so expand until none are left.
  while (/\u0000\d+\u0000/.test(text)) text = text.replace(/\u0000(\d+)\u0000/g, (_, id) => tokens[Number(id)]);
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
    /^<picture/i.test(line)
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
    if (/^<picture/i.test(line)) {
      const block = [];
      while (i < lines.length && lines[i].trim() !== "") block.push(lines[i++]);
      const pictures = block.join("\n").split("</picture>").filter((p) => p.trim());
      out.push(`<p class="pictures">${pictures.map((html) => {
        const dark = /srcset="([^"]+)"/.exec(html)[1];
        const [, light, attrs] = /<img src="([^"]+)"([^>]*)>/.exec(html);
        return `<img class="on-light" src="${assetUri(light)}"${attrs}><img class="on-dark" src="${assetUri(dark)}"${attrs}>`;
      }).join(" ")}</p>`);
      continue;
    }
    if (/^<\/?details/i.test(line) || /^<summary/i.test(line)) {
      out.push(line);
      i++;
      continue;
    }
    const fence = /^(`{3,})(.*)$/.exec(line);
    if (fence) {
      i++;
      const body = [];
      while (i < lines.length && lines[i].trimEnd() !== fence[1]) body.push(lines[i++]);
      i++;
      out.push(fence[2].trim() === "suggestion" ? suggestionCard(body) : codeBlock(fence[2].trim(), body));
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
      const align = /:-+:/.test(lines[i + 1]) ? " class=\"center\"" : "";
      i += 2;
      const rows = [];
      while (i < lines.length && /^\|/.test(lines[i])) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      let table = "<div class=\"table-wrap\"><table" + align + "><thead><tr>";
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
      const alert = /^> \[!(NOTE|WARNING|CAUTION)\]$/.exec(quote[0]);
      const inner = renderMarkdown((alert ? quote.slice(1) : quote).map((q) => q.replace(/^> ?/, "")).join("\n"));
      if (alert) {
        const kind = alert[1].toLowerCase();
        out.push(`<div class="alert ${kind}"><p class="alert-title">${ICONS[kind]}${kind[0].toUpperCase()}${kind.slice(1)}</p>${inner}</div>`);
      } else {
        out.push(`<blockquote>${inner}</blockquote>`);
      }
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

const ICONS = {
  note: '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="7" fill="none" stroke="currentColor" stroke-width="1.5"/><path d="M8 7v4.5M8 4.4v.2" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>',
  warning: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 1.6 15 14H1Z" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/><path d="M8 6v3.6M8 11.7v.2" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>',
  caution: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1Z" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/><path d="M8 4.5v4.2M8 11.3v.2" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>',
};

function codeBlock(language, lines) {
  const tone = (line) => (language !== "diff" ? "" : line.startsWith("+") ? "add" : line.startsWith("-") ? "del" : "");
  return `<pre tabindex="0"><code>${lines.map((line) => `<span class="${tone(line)}">${escapeHtml(line) || " "}</span>`).join("\n")}</code></pre>`;
}

function suggestionCard(lines) {
  const change = lines.length ? codeBlock("diff", lines.map((line) => `+${line}`)) : "<p>Deletes the commented line.</p>";
  return `<div class="suggestion"><header>Suggested change</header>${change}<footer>GitHub shows its Commit suggestion button here</footer></div>`;
}

function commentCard(comment) {
  return `<article class="inline-comment">
    <header><code>${escapeHtml(comment.path)}</code> line ${comment.line}${comment.side === "LEFT" ? ", old side" : ""}</header>
    <div class="md">${renderMarkdown(comment.body)}</div>
  </article>`;
}

// The same lines an agent reads: between the bare json fence and its close.
function agentPane(body) {
  const json = /\n```json\n([\s\S]*?)\n```\n/.exec(body)[1];
  const view = JSON.parse(json);
  const fixes = view.findings.filter((f) => f.fix).length;
  const facts = [["conclusion", view.conclusion], ["findings", view.findings.length], ["exact fixes", fixes], ["size", `${(json.length / 1024).toFixed(1)} KB`]];
  const code = escapeHtml(json).replace(/("(?:[^"\\]|\\.)*")(\s*:)?|\b(-?\d+(?:\.\d+)?|true|false|null)\b/g, (m, str, colon, lit) =>
    str ? (colon ? `<b class="k">${str}</b>${colon}` : `<b class="s">${str}</b>`) : `<b class="n">${lit}</b>`);
  return `<aside class="agent" aria-label="Agent view"><header><strong>Agent view</strong> the JSON in this comment</header>
    <dl>${facts.map(([k, v]) => `<div><dt>${k}</dt><dd>${escapeHtml(String(v))}</dd></div>`).join("")}</dl>
    <pre tabindex="0"><code>${code}</code></pre></aside>`;
}

function scenarioSection({ key, label }, index) {
  const body = fs.readFileSync(path.join(GOLDENS, `${key}.image-on.md`), "utf8");
  const text = fs.readFileSync(path.join(GOLDENS, `${key}.md`), "utf8");
  const comments = JSON.parse(fs.readFileSync(path.join(GOLDENS, `${key}.comments.json`), "utf8"));
  const inline = comments.length
    ? `<h2 class="inline-title">${comments.length} inline ${comments.length === 1 ? "comment" : "comments"} on the diff</h2>${comments.map(commentCard).join("")}`
    : `<p class="quiet">No inline comments: nothing needs a person.</p>`;
  return `<section data-scenario="${key}" aria-label="${label}"${index ? " hidden" : ""}>
    <div class="review"><article class="comment"><header><strong>diffotter</strong> <span class="bot">bot</span> reviewed</header><div class="md with-images">${renderMarkdown(body)}</div><div class="md text-only">${renderMarkdown(text)}</div></article>
    ${inline}</div>
    ${agentPane(body)}
  </section>`;
}

function renderPage() {
  const tabs = SCENARIOS.map(({ key, label }, i) => `<button type="button" data-set="scenario" data-value="${key}" aria-pressed="${i === 0}">${label}</button>`).join("");
  return `<!doctype html>
<html lang="en" data-theme="light" data-images="on" data-view="both">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>DiffOtter review preview</title>
<style>${CSS}</style>
</head>
<body>
<nav aria-label="Preview controls">
  <div class="group" role="group" aria-label="Review state">${tabs}</div>
  <div class="group" role="group" aria-label="View"><button type="button" data-set="view" data-value="both" aria-pressed="true">Both</button><button type="button" data-set="view" data-value="review" aria-pressed="false">Review</button><button type="button" data-set="view" data-value="agent" aria-pressed="false">Agent JSON</button></div>
  <div class="group" role="group" aria-label="Theme"><button type="button" data-set="theme" data-value="light" aria-pressed="true">Light</button><button type="button" data-set="theme" data-value="dark" aria-pressed="false">Dark</button></div>
  <div class="group" role="group" aria-label="Images"><button type="button" data-set="images" data-value="on" aria-pressed="true">Images on</button><button type="button" data-set="images" data-value="off" aria-pressed="false">Images off</button></div>
</nav>
<main>${SCENARIOS.map(scenarioSection).join("\n")}</main>
<p class="quiet page-note">Sample data. The text is the renderer's exact output; the frame around it imitates GitHub.</p>
<script>
(() => {
  const root = document.documentElement;
  const set = (name, value) => {
    if (name === "scenario") document.querySelectorAll("section").forEach((el) => { el.hidden = el.dataset.scenario !== value; });
    else root.dataset[name] = value;
    document.querySelectorAll('[data-set="' + name + '"]').forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.value === value)));
    root.dataset.layoutOverflow = String(root.scrollWidth > window.innerWidth);
  };
  document.querySelectorAll("[data-set]").forEach((b) => b.addEventListener("click", () => set(b.dataset.set, b.dataset.value)));
  set("theme", matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
  for (const [name, value] of new URLSearchParams(location.search)) {
    if (document.querySelector('[data-set="' + CSS.escape(name) + '"][data-value="' + CSS.escape(value) + '"]')) set(name, value);
  }
})();
</script>
</body>
</html>
`;
}

const CSS = `
:root{color-scheme:light;--bg:#fff;--soft:#f6f8fa;--fg:#1f2328;--quiet:#59636e;--line:#d1d9e0;--link:#0969da;--note:#0969da;--warn:#9a6700;--caution:#cf222e;--add:#dafbe1;--del:#ffebe9;--code:#818b981f;--str:#0a3069}
:root[data-theme=dark]{color-scheme:dark;--bg:#0d1117;--soft:#151b23;--fg:#f0f6fc;--quiet:#9198a1;--line:#3d444d;--link:#4493f8;--note:#4493f8;--warn:#d29922;--caution:#f85149;--add:#2ea04326;--del:#f8514926;--code:#656c7633;--str:#a5d6ff}
*{box-sizing:border-box}
body{margin:0;padding:16px;background:var(--bg);color:var(--fg);font:14px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI","Noto Sans",Helvetica,Arial,sans-serif}
nav{max-width:1480px;margin:0 auto 16px;display:flex;flex-wrap:wrap;gap:8px}
.group{display:flex;flex-wrap:wrap;border:1px solid var(--line);border-radius:8px;padding:2px;gap:2px}
button{font:inherit;font-size:13px;min-height:32px;padding:4px 10px;border:0;border-radius:6px;background:none;color:var(--quiet);cursor:pointer}
button:hover{color:var(--fg)}
button[aria-pressed=true]{background:var(--fg);color:var(--bg)}
button:focus-visible{outline:2px solid var(--link);outline-offset:1px}
main{max-width:1480px;margin:0 auto}
section{display:grid;gap:24px;align-items:start;grid-template-columns:minmax(0,1fr)}
[hidden]{display:none}
[data-view=review] .agent,[data-view=agent] .review{display:none}
.review,.agent{min-width:0;width:100%;max-width:920px}
.agent{border:1px solid var(--line);border-radius:6px;overflow:hidden}
.agent>header{padding:8px 16px;background:var(--soft);border-bottom:1px solid var(--line);color:var(--quiet);font-size:13px}
.agent>header strong{color:var(--fg)}
.agent dl{display:flex;flex-wrap:wrap;gap:8px 24px;margin:0;padding:12px 16px;border-bottom:1px solid var(--line)}
.agent dt{color:var(--quiet);font-size:12px}
.agent dd{margin:0;font-weight:600}
.agent pre{margin:0;padding:12px 16px 24px;overflow:auto;max-height:640px;font:12px/1.6 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
.agent b{font-weight:400}.k{color:var(--link)}.s{color:var(--str)}.n{color:var(--caution)}
@media (min-width:1100px){[data-view=both] section{grid-template-columns:minmax(0,1.35fr) minmax(0,1fr)}.agent{position:sticky;top:16px}}
.comment,.inline-comment{border:1px solid var(--line);border-radius:6px;overflow:hidden}
.comment>header,.inline-comment>header{padding:8px 16px;background:var(--soft);border-bottom:1px solid var(--line);color:var(--quiet);font-size:13px;overflow-wrap:anywhere}
.comment>header strong{color:var(--fg)}
.bot{border:1px solid var(--line);border-radius:99px;padding:0 6px;font-size:12px}
.md{padding:16px;overflow-wrap:break-word}
.inline-title{font-size:16px;margin:24px 0 8px}
.inline-comment{margin:0 0 12px;max-width:760px}
.quiet{color:var(--quiet);font-size:13px}
.page-note{max-width:1480px;margin:16px auto 0}
.md>:first-child{margin-top:0}.md>:last-child{margin-bottom:0}
.md h2{font-size:21px;line-height:1.25;margin:24px 0 16px;padding-bottom:.3em;border-bottom:1px solid var(--line)}
.md h3{font-size:17.5px;line-height:1.35;margin:24px 0 12px}
.md p,.md ul,.md pre,.md table,.md details{margin:0 0 16px}
.md ul{padding-left:2em}.md li+li{margin-top:.25em}
.md a{color:var(--link);text-decoration:underline;text-underline-offset:.2em}
.md code,.inline-comment header code{font:85%/1.45 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;background:var(--code);border-radius:6px;padding:.2em .4em}
.md pre{padding:12px 0;background:var(--soft);border-radius:6px;overflow:auto;font-size:14px}
.md pre code{display:inline-block;min-width:100%;padding:0;background:none;white-space:pre;tab-size:4}
.md pre span{display:inline-block;min-width:100%;padding:0 16px}
.add{background:var(--add)}.del{background:var(--del)}
.md img{max-width:100%;height:auto;vertical-align:middle}
[data-theme=light] .on-dark,[data-theme=dark] .on-light,[data-images=off] .with-images,[data-images=on] .text-only{display:none}
.md table{display:block;width:max-content;max-width:100%;overflow:auto;border-spacing:0;border-collapse:collapse}
.md th,.md td{padding:6px 13px;border:1px solid var(--line);text-align:left}
.md tr:nth-child(2n){background:var(--soft)}
.md .center :is(th,td){text-align:center}
.md summary{cursor:pointer}
.md details[open]>summary{margin-bottom:12px}
.md blockquote{margin:0 0 16px;padding:0 1em;color:var(--quiet);border-left:.25em solid var(--line)}
.alert{--tone:var(--note);margin:0 0 16px;padding:8px 16px;border-left:.25em solid var(--tone)}
.alert.warning{--tone:var(--warn)}.alert.caution{--tone:var(--caution)}
.alert>:last-child{margin-bottom:0}
.alert-title{display:flex;align-items:center;gap:8px;color:var(--tone);font-weight:500}
.alert-title svg{width:16px;height:16px}
.suggestion{margin:0 0 16px;border:1px solid var(--line);border-radius:6px;overflow:hidden}
.suggestion>*{margin:0!important}
.suggestion pre{border-radius:0}
.suggestion>p{padding:12px 16px;background:var(--del)}
.suggestion header,.suggestion footer{padding:8px 16px;font-size:13px;color:var(--quiet)}
.suggestion header{border-bottom:1px solid var(--line)}
.suggestion footer{border-top:1px solid var(--line)}
@media (max-width:640px){body{padding:8px}.md{padding:12px}button{min-height:40px}}
`;

fs.writeFileSync(path.join(OUT, "index.html"), renderPage());
console.log(`review_gallery: wrote ${path.join(OUT, "index.html")}`);
