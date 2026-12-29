import fs from "node:fs";
import path from "node:path";

const srcDir = path.resolve("src");
const uiDir = path.join(srcDir, "components", "ui");

const rules = [
  { name: "native <select>", re: /<select\b/g },
  { name: 'native type="date"', re: /type=["']date["']/g },
  { name: 'raw type="checkbox"', re: /type=["']checkbox["']/g },
  {
    name: "raw title= attribute on HTML element",
    re: /<(?:div|span|button|a|p|li|td|th|tr|dt|dd|section|article|header|footer|aside|main|nav|label|svg|img|input|textarea|kbd|code|pre|strong|em|h[1-6])\b[^>]*\btitle=/g,
  },
];

const violations = [];

function walk(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walk(full);
      continue;
    }
    if (!entry.name.endsWith(".tsx")) continue;
    if (full.startsWith(uiDir + path.sep)) continue;
    const content = fs.readFileSync(full, "utf8");
    for (const rule of rules) {
      let match;
      rule.re.lastIndex = 0;
      while ((match = rule.re.exec(content)) !== null) {
        const line = content.slice(0, match.index).split("\n").length;
        const rel = path.relative(process.cwd(), full);
        violations.push(`${rel}:${line}: disallowed ${rule.name}`);
      }
    }
  }
}

walk(srcDir);

if (violations.length > 0) {
  console.error("Own-controls lint failed (R50-15):");
  for (const v of violations) console.error("  " + v);
  process.exit(1);
}
console.log("check_own_controls: OK (0 disallowed native controls outside src/components/ui)");
