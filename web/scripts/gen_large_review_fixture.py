#!/usr/bin/env python3
"""Create a deterministic synthetic large-review git fixture.

The fixture mirrors the shape of a large live pull request (97 files, 7230
changed lines, 50 code files, 19 test files, plus docs, config, lock and
generated files). All content is synthetic and safe for offline QA.
"""

from __future__ import annotations

import argparse
import os
import subprocess
import sys
from pathlib import Path

TOTAL_FILES = 97
TOTAL_CHANGED_LINES = 7230

# (path, category, added, deleted)
FIXED_FILES: list[tuple[str, str, int, int]] = [
    (".env.example", "config", 11, 0),
    ("AGENTS.md", "docs", 2, 2),
    ("CHANGELOG.md", "docs", 23, 0),
    ("README.md", "docs", 2, 2),
    ("go.mod", "config", 1, 1),
    ("llms.txt", "docs", 1, 1),
    ("openapi.yaml", "config", 320, 10),
    ("apps/web/e2e/intelligence.spec.ts", "test", 17, 0),
    ("apps/web/src/components/findings.tsx", "code", 6, 0),
    ("apps/web/src/components/intelligence/cwe-tag.tsx", "code", 127, 0),
    ("apps/web/src/components/intelligence/feed-inspector.tsx", "code", 17, 1),
    ("apps/web/src/components/intelligence/feed-tab.tsx", "code", 1, 1),
    ("apps/web/src/components/intelligence/matches-tab.tsx", "code", 1, 1),
    ("apps/web/src/components/intelligence/model.ts", "code", 33, 1),
    ("apps/web/src/components/intelligence/news-feeds-tab.tsx", "code", 778, 0),
    ("apps/web/src/components/intelligence/source-card.tsx", "code", 7, 0),
    ("internal/api/intel_query.go", "code", 36, 0),
    ("internal/api/intel_query_test.go", "test", 16, 0),
]

# Remaining files to reach 50 code + 19 test + docs + config + lock/generated.
# Counts are checked by the assertions below.
CODE_PATHS = [
    "apps/web/src/components/intelligence/confidence-meter.tsx",
    "apps/web/src/components/intelligence/cve-table.tsx",
    "apps/web/src/components/intelligence/evidence-panel.tsx",
    "apps/web/src/components/intelligence/feed-health.tsx",
    "apps/web/src/components/intelligence/feed-list.tsx",
    "apps/web/src/components/intelligence/feed-scheduler.ts",
    "apps/web/src/components/intelligence/feed-settings.tsx",
    "apps/web/src/components/intelligence/feed-status-pill.tsx",
    "apps/web/src/components/intelligence/feed-sync-button.tsx",
    "apps/web/src/components/intelligence/intel-format.ts",
    "apps/web/src/components/intelligence/intel-header.tsx",
    "apps/web/src/components/intelligence/intel-page.tsx",
    "apps/web/src/components/intelligence/intel-search.tsx",
    "apps/web/src/components/intelligence/match-score.tsx",
    "apps/web/src/components/intelligence/news-card.tsx",
    "apps/web/src/components/intelligence/news-feed-form.tsx",
    "apps/web/src/components/intelligence/news-feed-row.tsx",
    "apps/web/src/components/intelligence/news-feed-settings.tsx",
    "apps/web/src/components/intelligence/news-feed-source-list.tsx",
    "apps/web/src/components/intelligence/news-feed-url.ts",
    "apps/web/src/components/intelligence/report-evidence.tsx",
    "apps/web/src/components/intelligence/report-preview.tsx",
    "apps/web/src/components/intelligence/report-safety.ts",
    "apps/web/src/components/intelligence/report-section.tsx",
    "apps/web/src/components/intelligence/source-detail.tsx",
    "apps/web/src/components/intelligence/source-form.tsx",
    "apps/web/src/components/intelligence/source-health.tsx",
    "apps/web/src/components/intelligence/source-list.tsx",
    "apps/web/src/components/intelligence/source-status.tsx",
    "apps/web/src/components/intelligence/status-dot.tsx",
    "apps/web/src/lib/intelligence/feed-client.ts",
    "apps/web/src/lib/intelligence/feed-format.ts",
    "apps/web/src/lib/intelligence/feed-model.ts",
    "apps/web/src/lib/intelligence/feed-normalize.ts",
    "apps/web/src/lib/intelligence/news-types.ts",
    "internal/api/intel_handlers.go",
    "internal/api/intel_search.go",
    "internal/intel/feed.go",
    "internal/intel/feed_normalize.go",
    "internal/intel/feed_store.go",
    "internal/intel/report.go",
    "internal/intel/source_registry.go",
    "internal/store/intelligence.go",
]

TEST_PATHS = [
    "apps/web/src/components/intelligence/cwe-tag.test.tsx",
    "apps/web/src/components/intelligence/feed-inspector.test.tsx",
    "apps/web/src/components/intelligence/feed-list.test.tsx",
    "apps/web/src/components/intelligence/feed-scheduler.test.ts",
    "apps/web/src/components/intelligence/intel-format.test.ts",
    "apps/web/src/components/intelligence/match-score.test.ts",
    "apps/web/src/components/intelligence/news-feed-url.test.ts",
    "apps/web/src/components/intelligence/report-safety.test.ts",
    "apps/web/src/lib/intelligence/feed-format.test.ts",
    "apps/web/src/lib/intelligence/feed-normalize.test.ts",
    "internal/intel/feed_normalize_test.go",
    "internal/intel/feed_store_test.go",
    "internal/intel/handlers_test.go",
    "internal/intel/health_test.go",
    "internal/intel/report_safety_test.go",
    "internal/intel/source_status_test.go",
    "internal/store/intelligence_test.go",
    "apps/web/e2e/news-feeds.spec.ts",
]

DOCS_PATHS = [
    "docs/INTELLIGENCE.md",
    "docs/NEWS_FEEDS.md",
    "docs/REPORT_SAFETY.md",
    "docs/releases/2026-12-29-intelligence.md",
]

CONFIG_PATHS = [
    "Dockerfile",
    "docker-compose.yml",
    ".github/workflows/ci.yml",
    "Makefile",
    "go.sum",
    ".goreleaser.yaml",
    ".github/workflows/release.yml",
    "deploy/k8s/configmap.yaml",
]

LOCK_PATHS = [
    "pnpm-lock.yaml",
    "package-lock.json",
    "web/src/api/schema.d.ts",
    "internal/webui/dist/assets/index-old.js",
    "web/public/brand/charts/label-confidence-high.svg",
    "web/public/brand/charts/label-confidence-medium.svg",
    "web/public/brand/charts/label-confidence-low.svg",
    "apps/web/public/feed-sample.json",
    "apps/web/public/news-sample.xml",
]

# Fixed entries: 9 code + 2 test + 4 docs + 3 config = 18.
# Generic entries: 41 code + 17 test + 4 docs + 8 config + 9 lock = 79; 18 + 79 = 97.
assert len(FIXED_FILES) == 18
CODE_PATHS = CODE_PATHS[: 50 - 9]
TEST_PATHS = TEST_PATHS[: 19 - 2]
assert len(CODE_PATHS) == 41, len(CODE_PATHS)
assert len(TEST_PATHS) == 17, len(TEST_PATHS)
assert len(DOCS_PATHS) + 4 == 8
assert len(CONFIG_PATHS) + 3 == 11
assert len(LOCK_PATHS) == 9
assert 18 + len(CODE_PATHS) + len(TEST_PATHS) + len(DOCS_PATHS) + len(CONFIG_PATHS) + len(LOCK_PATHS) == TOTAL_FILES


def run(cwd: Path, *args: str) -> None:
    env = os.environ.copy()
    env.setdefault("GIT_AUTHOR_NAME", "QA Bot")
    env.setdefault("GIT_AUTHOR_EMAIL", "qa@example.com")
    env.setdefault("GIT_COMMITTER_NAME", "QA Bot")
    env.setdefault("GIT_COMMITTER_EMAIL", "qa@example.com")
    subprocess.run(args, cwd=str(cwd), env=env, check=True, stdout=subprocess.DEVNULL)


def code_lines(path: str, count: int, offset: int = 0) -> list[str]:
    lines: list[str] = []
    is_go = path.endswith(".go")
    is_tsx = path.endswith(".tsx")
    for i in range(count):
        n = offset + i + 1
        if is_go:
            if i % 7 == 0:
                lines.append(f"// synthetic feature line {n} for {path}")
            elif i % 7 == 1:
                lines.append(f"func feature{n}(input string) string {{")
            elif i % 7 == 2:
                lines.append(f"\treturn strings.TrimSpace(input) + \"-{n}\"")
            elif i % 7 == 3:
                lines.append("}")
            else:
                lines.append(f"\tvalue{n} := \"synthetic value {n}\"")
        elif is_tsx:
            if i % 8 == 0:
                lines.append(f"export function Feature{n}({{ label }}: {{ label: string }}) {{")
            elif i % 8 == 1:
                lines.append(f"  const title = `${{label}} {n}`;")
            elif i % 8 == 2:
                lines.append("  return (")
            elif i % 8 == 3:
                lines.append("    <section className=\"flex flex-col gap-2 p-3\">")
            elif i % 8 == 4:
                lines.append("      <h3 className=\"text-[13px] font-semibold text-ink\">{title}</h3>")
            elif i % 8 == 5:
                lines.append("      <p className=\"text-[13px] text-ink-muted\">Synthetic intelligence detail.</p>")
            elif i % 8 == 6:
                lines.append("    </section>")
            else:
                lines.append("  );")
        else:
            if i % 6 == 0:
                lines.append(f"// synthetic module line {n} for {path}")
            elif i % 6 == 1:
                lines.append(f"export const feature{n} = {{ id: {n}, label: \"value {n}\" }};")
            elif i % 6 == 2:
                lines.append(f"export function normalize{n}(value: string): string {{")
            elif i % 6 == 3:
                lines.append("  return value.trim().toLowerCase();")
            elif i % 6 == 4:
                lines.append("}")
            else:
                lines.append(f"export type Feature{n} = {{ id: number; label: string }};")
    return lines


def test_lines(path: str, count: int) -> list[str]:
    lines: list[str] = []
    is_go = path.endswith(".go")
    for i in range(count):
        n = i + 1
        if is_go:
            lines.append(f"func TestSyntheticFeature{n}(t *testing.T) {{ t.Parallel() }}")
        elif path.endswith(".spec.ts") or path.endswith(".spec.tsx"):
            lines.append(f"test(\"synthetic case {n}\", async () => {{ expect({n}).toBe({n}); }});")
        else:
            lines.append(f"test(\"synthetic unit {n}\", () => {{ if ({n} < 0) throw new Error(\"x\"); }});")
    return lines


def doc_lines(path: str, count: int) -> list[str]:
    lines: list[str] = []
    title = Path(path).stem.replace("_", " ").replace("-", " ")
    lines.append(f"# {title.title()}")
    lines.append("")
    for i in range(max(0, count - 3)):
        lines.append(f"Synthetic documentation line {i + 1} describing the intelligence feeds workflow.")
    if count >= 3:
        lines.append("")
    return lines[:count]


def config_lines(path: str, count: int) -> list[str]:
    if path == ".env.example":
        return [
            "# Synthetic example configuration for large-review visual QA.",
            "# PARCELOT_BOOTSTRAP_ORG is required for the sample scanner.",
            "PARCELOT_BOOTSTRAP_ORG=parcelot",
            "",
            "# Vulnerability intelligence mirrors (optional).",
            "# Daily background refresh of lightweight mirrors; full OSV dump stays manual.",
            "PARCELOT_AUTO_SYNC_INTELLIGENCE=true",
            "# Security news feeds are easiest to manage in the console: Intelligence -> News feeds.",
            "# (one-click presets, URL discovery, pause/edit/delete). The ENV map below is optional.",
            "PARCELOT_INTEL_NEWS_FEEDS={\"bleepingcomputer\":\"https://www.bleepingcomputer.com/feed/\"}",
            "",
        ][:count]
    if path.endswith((".yaml", ".yml")):
        out = [f"# synthetic config for {path}"]
        for i in range(1, count):
            out.append(f"field{i}: \"synthetic value {i}\"")
        return out[:count]
    if path == "Dockerfile":
        out = ["FROM scratch", "COPY . /app"]
        while len(out) < count:
            out.append(f"# synthetic build step {len(out) + 1}")
        return out[:count]
    if path.endswith(".json"):
        import json

        payload = {f"entry{i}": {"synthetic": True, "index": i} for i in range(max(1, count // 4))}
        text = json.dumps(payload, indent=2).splitlines()
        while len(text) < count:
            text.append("// synthetic padding")
        return text[:count]
    out = [f"# synthetic config for {path}"]
    for i in range(1, count):
        out.append(f"value_{i} := \"synthetic-{i}\"")
    return out[:count]


def lock_lines(path: str, count: int) -> list[str]:
    if path.endswith(".svg"):
        out = [
            "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"64\" height=\"20\">",
            "<rect width=\"64\" height=\"20\" rx=\"4\" fill=\"#171914\"/>",
            "<text x=\"6\" y=\"14\" fill=\"#ffb24e\">synthetic</text>",
        ]
        while len(out) < count:
            out.append(f"<!-- synthetic label line {len(out) + 1} -->")
        return out[:count]
    if path.endswith(".xml"):
        out = ["<?xml version=\"1.0\"?>", "<rss><channel><title>Synthetic feed</title>"]
        for i in range(max(0, count - 3)):
            out.append(f"<item><title>Synthetic item {i + 1}</title></item>")
        out.append("</channel></rss>")
        return out[:count]
    out = [f"# synthetic lock/generated file: {path}"]
    for i in range(1, count):
        out.append(f"entry_{i}: \"sha256-{i:064d}\"")
    return out[:count]


def intel_query_lines(count: int) -> list[str]:
    """Valid Go with two deterministic issues (SQL concat, default HTTP client)."""
    lines = [
        "package api",
        "",
        "import (",
        '\t"database/sql"',
        '\t"net/http"',
        '\t"strings"',
        ")",
        "",
        "// Synthetic demo helper with an unsafe query for large-review QA.",
        "func lookupUser(db *sql.DB, id string) (*sql.Rows, error) {",
        "\tquery := \"SELECT id FROM items WHERE id = '\" + id + \"'\"",
        "\treturn db.Query(query)",
        "}",
        "",
        "func newHTTPClient() *http.Client {",
        "\treturn &http.Client{}",
        "}",
        "",
        "func normalizeID(input string) string {",
        "\treturn strings.TrimSpace(input)",
        "}",
    ]
    while len(lines) < count:
        lines.append(f"// synthetic query helper line {len(lines) + 1}")
    return lines[:count]


def content_for(path: str, category: str, count: int) -> list[str]:
    if path == "internal/api/intel_query.go":
        return intel_query_lines(count)
    if category == "code":
        return code_lines(path, count)
    if category == "test":
        return test_lines(path, count)
    if category == "docs":
        return doc_lines(path, count)
    if category == "config":
        return config_lines(path, count)
    return lock_lines(path, count)


def assign_generic_churn(count: int, total: int) -> list[int]:
    """Distribute `total` changed lines across `count` files deterministically."""
    if count == 0:
        return []
    minimum = 1 if count > total else 2
    remaining = total - minimum * count
    if remaining < 0:
        raise ValueError(f"total {total} too small for {count} files")
    # Deterministic varied weights, then adjust the largest file for the remainder.
    pattern = [23, 17, 61, 11, 37, 7, 83, 29, 13, 47, 19, 73, 5, 41, 31]
    weights = [pattern[i % len(pattern)] for i in range(count)]
    weight_sum = sum(weights)
    alloc = [minimum + (remaining * w) // weight_sum for w in weights]
    leftover = total - sum(alloc)
    alloc[-1] += leftover
    return alloc


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("target", help="directory to initialize as a synthetic git repo")
    args = parser.parse_args()

    root = Path(args.target).resolve()
    if root.exists() and any(root.iterdir()):
        print(f"target {root} is not empty", file=sys.stderr)
        return 1
    root.mkdir(parents=True, exist_ok=True)

    fixed_churn = sum(a + d for _, _, a, d in FIXED_FILES)
    generic_specs: list[tuple[str, str, int, int]] = []
    for p in CODE_PATHS:
        generic_specs.append((p, "code", 0, 0))
    for p in TEST_PATHS:
        generic_specs.append((p, "test", 0, 0))
    for p in DOCS_PATHS:
        generic_specs.append((p, "docs", 0, 0))
    for p in CONFIG_PATHS:
        generic_specs.append((p, "config", 0, 0))
    for p in LOCK_PATHS:
        generic_specs.append((p, "lock", 0, 0))

    remaining = TOTAL_CHANGED_LINES - fixed_churn
    allocations = assign_generic_churn(len(generic_specs), remaining)
    specs: list[tuple[str, str, int, int]] = list(FIXED_FILES)
    for (path, cat, _, _), churn in zip(generic_specs, allocations):
        # Add-only for most files; a deterministic subset carries small deletions.
        deleted = 0
        if cat in ("code", "test", "docs", "config") and churn >= 12 and (sum(ord(c) for c in path) % 5 == 0):
            deleted = min(4, churn // 4)
        specs.append((path, cat, churn - deleted, deleted))

    # Create base versions for modified files, then write final content.
    run(root, "git", "init", "-q")
    run(root, "git", "branch", "-m", "main")

    base_contents: dict[str, list[str]] = {}
    final_contents: dict[str, list[str]] = {}
    for path, cat, added, deleted in specs:
        target = root / path
        target.parent.mkdir(parents=True, exist_ok=True)
        if deleted > 0:
            # Modified file: base has `deleted` removed lines plus two stable context lines.
            if path.endswith(".go"):
                removed = [f"// removed synthetic line {i + 1}" for i in range(deleted)]
                stable_tail = ["package main", ""]
            elif path.endswith((".tsx", ".ts")):
                removed = [f"// removed synthetic line {i + 1}" for i in range(deleted)]
                stable_tail = ["export {};", ""]
            elif cat == "docs":
                removed = [f"Old synthetic line {i + 1} for {path}" for i in range(deleted)]
                stable_tail = ["", "Kept context line."]
            elif cat == "config":
                removed = [f"old_setting_{i + 1} = \"old-{i + 1}\"" for i in range(deleted)]
                stable_tail = ["# kept context", ""]
            else:
                removed = [f"old synthetic test {i + 1}" for i in range(deleted)]
                stable_tail = ["// kept context", ""]
            added_lines = content_for(path, cat, added)
            while len(added_lines) < added:
                added_lines.append(f"// synthetic added line {len(added_lines) + 1}")
            base_contents[path] = removed + stable_tail
            final_contents[path] = added_lines[:added] + stable_tail
        else:
            final_lines = content_for(path, cat, added)
            while len(final_lines) < added:
                final_lines.append(f"// synthetic line {len(final_lines) + 1}")
            final_contents[path] = final_lines
            base_contents[path] = []
        if base_contents[path]:
            target.write_text("\n".join(base_contents[path]) + "\n", encoding="utf-8")

    # Commit base (including deleted-line files), then write final changes.
    for path, lines in base_contents.items():
        if lines:
            (root / path).write_text("\n".join(lines) + "\n", encoding="utf-8")
    run(root, "git", "add", "-A")
    run(root, "git", "commit", "-q", "-m", "synthetic baseline")

    for path, lines in final_contents.items():
        target = root / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text("\n".join(lines) + "\n", encoding="utf-8")

    # Stage everything so `diffotter ui --local --staged` (or the Staged scope)
    # captures the complete large review, including newly added files.
    run(root, "git", "add", "-A")

    # Verify totals against git.
    numstat = subprocess.check_output(["git", "diff", "--cached", "--numstat"], cwd=str(root), text=True)
    rows = [line.split("\t") for line in numstat.strip().splitlines() if line]
    total = sum(int(a) + int(d) for a, d, _ in rows if a.isdigit() and d.isdigit())
    code = sum(1 for _, _, p in rows if p in CODE_PATHS or p in [f[0] for f in FIXED_FILES if f[1] == "code"])
    tests = sum(1 for _, _, p in rows if p in TEST_PATHS or p in [f[0] for f in FIXED_FILES if f[1] == "test"])
    print(f"files={len(rows)} changed_lines={total} code={code} tests={tests} root={root}")
    if len(rows) != TOTAL_FILES or total != TOTAL_CHANGED_LINES:
        print(f"expected files={TOTAL_FILES} changed_lines={TOTAL_CHANGED_LINES}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
