export type SyntaxLang = "go" | "ts" | "python" | "rust" | "toml" | "sql" | "yaml" | "json" | "bash" | "dockerfile" | "plain";

export type TokenKind = "plain" | "kw" | "str" | "num" | "cmt" | "type" | "fn" | "key";

export interface SyntaxToken {
  kind: TokenKind;
  text: string;
}

export function detectLanguage(filePath: string): SyntaxLang {
  const lower = filePath.toLowerCase();
  const base = lower.split("/").pop() ?? lower;
  if (base === "dockerfile" || base.startsWith("dockerfile.") || base.endsWith(".dockerfile")) return "dockerfile";
  if (lower.endsWith(".go")) return "go";
  if (lower.endsWith(".ts") || lower.endsWith(".tsx") || lower.endsWith(".js") || lower.endsWith(".jsx") || lower.endsWith(".mjs") || lower.endsWith(".cjs")) return "ts";
  if (lower.endsWith(".py")) return "python";
  if (lower.endsWith(".rs")) return "rust";
  if (lower.endsWith(".toml")) return "toml";
  if (lower.endsWith(".sql")) return "sql";
  if (lower.endsWith(".yml") || lower.endsWith(".yaml")) return "yaml";
  if (lower.endsWith(".json")) return "json";
  if (lower.endsWith(".sh") || lower.endsWith(".bash")) return "bash";
  return "plain";
}

const KEYWORDS: Record<Exclude<SyntaxLang, "plain" | "json">, Set<string>> = {
  go: new Set([
    "package", "import", "func", "return", "var", "const", "type", "struct", "interface",
    "if", "else", "for", "range", "switch", "case", "default", "break", "continue",
    "defer", "go", "select", "chan", "map", "make", "new", "nil", "true", "false", "err",
  ]),
  ts: new Set([
    "import", "export", "from", "function", "const", "let", "var", "return", "async", "await",
    "if", "else", "for", "while", "switch", "case", "default", "break", "continue", "try", "catch", "finally", "throw",
    "type", "interface", "class", "extends", "implements", "new", "null", "undefined", "true", "false", "typeof", "void",
  ]),
  python: new Set([
    "def", "class", "import", "from", "as", "return", "if", "elif", "else", "for", "in", "while",
    "try", "except", "finally", "with", "raise", "pass", "break", "continue", "and", "or", "not", "None", "True", "False", "lambda", "async", "await",
  ]),
  rust: new Set([
    "fn", "let", "mut", "const", "struct", "enum", "trait", "impl", "pub", "use", "mod", "crate",
    "match", "if", "else", "for", "in", "while", "loop", "return", "async", "await", "where", "type", "as", "ref", "move", "unsafe", "true", "false", "Some", "None", "Ok", "Err", "Self",
  ]),
  toml: new Set(["true", "false"]),
  sql: new Set([
    "SELECT", "FROM", "WHERE", "INSERT", "INTO", "VALUES", "UPDATE", "SET", "DELETE", "DROP", "TABLE", "ALTER", "ADD",
    "CREATE", "INDEX", "IF", "EXISTS", "NOT", "NULL", "PRIMARY", "KEY", "DEFAULT", "CHECK", "REFERENCES", "ON", "AND", "OR",
    "ORDER", "BY", "GROUP", "LIMIT", "JOIN", "LEFT", "INNER", "UNIQUE", "RETURNING", "TRUE", "FALSE", "TEXT", "INT", "BOOLEAN", "TIMESTAMPTZ", "JSONB", "TRUNCATE",
  ]),
  yaml: new Set(["true", "false", "null", "yes", "no"]),
  bash: new Set(["if", "then", "else", "elif", "fi", "for", "in", "do", "done", "case", "esac", "export", "local", "set", "return", "exit"]),
  dockerfile: new Set(["FROM", "RUN", "CMD", "LABEL", "EXPOSE", "ENV", "ADD", "COPY", "ENTRYPOINT", "VOLUME", "USER", "WORKDIR", "ARG", "AS"]),
};

const YAML_KEY_RE = /^(-?\s*)([A-Za-z0-9_.-]+)(\s*:)/;
const TOML_KEY_RE = /^(-?\s*)([A-Za-z0-9_.-]+)(\s*=)/;
const MAX_TOKEN_CACHE_PER_LANG = 512;
const MAX_CACHEABLE_LINE_LEN = 200;
const tokenCaches: Partial<Record<SyntaxLang, Map<string, SyntaxToken[]>>> = {};

function getLangCache(lang: SyntaxLang): Map<string, SyntaxToken[]> {
  let cache = tokenCaches[lang];
  if (!cache) {
    cache = new Map();
    tokenCaches[lang] = cache;
  }
  return cache;
}

function isIdentStart(code: number): boolean {
  return (code >= 65 && code <= 90) || (code >= 97 && code <= 122) || code === 95;
}

function isIdentPart(code: number): boolean {
  return isIdentStart(code) || (code >= 48 && code <= 57);
}

function isDigit(code: number): boolean {
  return code >= 48 && code <= 57;
}

function isHex(code: number): boolean {
  return isDigit(code) || (code >= 65 && code <= 70) || (code >= 97 && code <= 102);
}

function hasLowerAlpha(word: string): boolean {
  for (let k = 1; k < word.length; k++) {
    const c = word.charCodeAt(k);
    if (c >= 97 && c <= 122) return true;
  }
  return false;
}

function scanNumberEnd(text: string, start: number, n: number): number {
  let j = start;
  if (text.charCodeAt(j) === 48 && j + 1 < n) {
    const next = text.charCodeAt(j + 1);
    if (next === 120 || next === 88) {
      j += 2;
      while (j < n && isHex(text.charCodeAt(j))) j++;
      return j > start + 2 ? j : start + 1;
    }
    if (next === 111 || next === 79) {
      j += 2;
      while (j < n && text.charCodeAt(j) >= 48 && text.charCodeAt(j) <= 55) j++;
      return j > start + 2 ? j : start + 1;
    }
  }
  while (j < n && isDigit(text.charCodeAt(j))) j++;
  if (j < n && text.charCodeAt(j) === 46 && j + 1 < n && isDigit(text.charCodeAt(j + 1))) {
    j++;
    while (j < n && isDigit(text.charCodeAt(j))) j++;
  }
  return j;
}

export function tokenizeLine(text: string, lang: SyntaxLang): SyntaxToken[] {
  if (!text || lang === "plain") {
    return [{ kind: "plain", text }];
  }
  const n = text.length;
  const cacheable = n <= MAX_CACHEABLE_LINE_LEN;
  let cache: Map<string, SyntaxToken[]> | null = null;
  if (cacheable) {
    cache = getLangCache(lang);
    const hit = cache.get(text);
    if (hit) return hit;
  }

  const tokens: SyntaxToken[] = [];
  let plainStart = -1;
  let i = 0;
  let trimmedStart = 0;
  while (trimmedStart < n && text.charCodeAt(trimmedStart) <= 32) trimmedStart++;
  if ((lang === "yaml" || lang === "toml") && trimmedStart < n) {
    const rest = trimmedStart === 0 ? text : text.slice(trimmedStart);
    const keyMatch = (lang === "toml" ? TOML_KEY_RE : YAML_KEY_RE).exec(rest);
    if (keyMatch) {
      const lead = keyMatch[1] ?? "";
      const key = keyMatch[2] ?? "";
      const sep = keyMatch[3] ?? "";
      const prefixEnd = trimmedStart + lead.length;
      if (prefixEnd > 0) {
        tokens.push({ kind: "plain", text: text.slice(0, prefixEnd) });
      }
      if (key) {
        tokens.push({ kind: "key", text: key });
      }
      if (sep) {
        plainStart = prefixEnd + key.length;
      }
      i = trimmedStart + keyMatch[0].length;
    }
  }

  const kwSet = lang === "json" ? null : KEYWORDS[lang];

  while (i < n) {
    const code = text.charCodeAt(i);
    const next = i + 1 < n ? text.charCodeAt(i + 1) : 0;

    // Single-line comments
    if (
      ((lang === "go" || lang === "ts" || lang === "rust") && code === 47 && next === 47) ||
      (lang === "sql" && code === 45 && next === 45) ||
      ((lang === "python" || lang === "yaml" || lang === "toml" || lang === "bash" || lang === "dockerfile") && code === 35)
    ) {
      if (plainStart >= 0) {
        tokens.push({ kind: "plain", text: text.slice(plainStart, i) });
        plainStart = -1;
      }
      tokens.push({ kind: "cmt", text: text.slice(i) });
      break;
    }

    // Quoted strings (double, single, backtick)
    if (code === 34 || code === 39 || (code === 96 && (lang === "go" || lang === "ts"))) {
      let j = i + 1;
      while (j < n) {
        const c = text.charCodeAt(j);
        if (c === 92 && code !== 96) {
          j += 2;
          continue;
        }
        if (c === code) {
          j++;
          break;
        }
        j++;
      }
      if (plainStart >= 0) {
        tokens.push({ kind: "plain", text: text.slice(plainStart, i) });
        plainStart = -1;
      }
      const lit = text.slice(i, j);
      if (lang === "json") {
        let k = j;
        while (k < n && text.charCodeAt(k) <= 32) k++;
        tokens.push({ kind: k < n && text.charCodeAt(k) === 58 ? "key" : "str", text: lit });
      } else {
        tokens.push({ kind: "str", text: lit });
      }
      i = j;
      continue;
    }

    // Numbers
    if (isDigit(code)) {
      if (plainStart >= 0) {
        tokens.push({ kind: "plain", text: text.slice(plainStart, i) });
        plainStart = -1;
      }
      const end = scanNumberEnd(text, i, n);
      tokens.push({ kind: "num", text: text.slice(i, end) });
      i = end;
      continue;
    }

    // Words (keywords, types, function calls)
    if (isIdentStart(code)) {
      let j = i + 1;
      while (j < n && isIdentPart(text.charCodeAt(j))) j++;
      const word = text.slice(i, j);
      const after = j < n ? text.charCodeAt(j) : 0;
      let kind: TokenKind = "plain";
      if (lang === "json") {
        if (word === "true" || word === "false" || word === "null") kind = "kw";
      } else if (
        kwSet &&
        (kwSet.has(word) ||
          (lang === "sql" && kwSet.has(word.toUpperCase())) ||
          (lang === "dockerfile" && i === trimmedStart && kwSet.has(word.toUpperCase())))
      ) {
        kind = "kw";
      } else if (after === 40) {
        kind = "fn";
      } else if (code >= 65 && code <= 90 && word.length > 1 && hasLowerAlpha(word)) {
        kind = "type";
      }
      if (kind === "plain") {
        if (plainStart < 0) plainStart = i;
      } else {
        if (plainStart >= 0) {
          tokens.push({ kind: "plain", text: text.slice(plainStart, i) });
          plainStart = -1;
        }
        tokens.push({ kind, text: word });
      }
      i = j;
      continue;
    }

    // Track consecutive punctuation/whitespace in O(1) until the next non-plain token.
    if (plainStart < 0) plainStart = i;
    let j = i + 1;
    while (j < n) {
      const c = text.charCodeAt(j);
      if (isIdentStart(c) || isDigit(c) || c === 34 || c === 39 || c === 96 || c === 47 || c === 45 || c === 35) {
        break;
      }
      j++;
    }
    i = j;
  }

  if (plainStart >= 0) {
    tokens.push({ kind: "plain", text: text.slice(plainStart) });
  }

  if (cache) {
    if (cache.size >= MAX_TOKEN_CACHE_PER_LANG) {
      cache.clear();
    }
    cache.set(text, tokens);
  }
  return tokens;
}
