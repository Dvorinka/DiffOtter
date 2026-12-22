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

const WORD_RE = /^[A-Za-z_][A-Za-z0-9_]*/;
const NUM_RE = /^(?:0x[0-9a-fA-F]+|0o[0-7]+|\d+(?:\.\d+)?)/;

export function tokenizeLine(text: string, lang: SyntaxLang): SyntaxToken[] {
  if (!text || lang === "plain") {
    return [{ kind: "plain", text }];
  }
  const tokens: SyntaxToken[] = [];
  const push = (kind: TokenKind, chunk: string) => {
    if (!chunk) return;
    const prev = tokens[tokens.length - 1];
    if (prev && prev.kind === kind) {
      prev.text += chunk;
    } else {
      tokens.push({ kind, text: chunk });
    }
  };

  let i = 0;
  const n = text.length;
  const trimmedStart = text.search(/\S/);
  if ((lang === "yaml" || lang === "toml") && trimmedStart >= 0) {
    const rest = text.slice(trimmedStart);
    const sep = lang === "toml" ? "=" : ":";
    const keyMatch = rest.match(new RegExp(`^(-?\\s*)([A-Za-z0-9_.-]+)(\\s*${sep})`));
    if (keyMatch) {
      push("plain", text.slice(0, trimmedStart) + (keyMatch[1] ?? ""));
      push("key", keyMatch[2] ?? "");
      push("plain", keyMatch[3] ?? "");
      i = trimmedStart + keyMatch[0].length;
    }
  }

  while (i < n) {
    const ch = text[i] ?? "";
    const next = text[i + 1] ?? "";

    // Single-line comments
    if (
      ((lang === "go" || lang === "ts" || lang === "rust") && ch === "/" && next === "/") ||
      (lang === "sql" && ch === "-" && next === "-") ||
      ((lang === "python" || lang === "yaml" || lang === "toml" || lang === "bash" || lang === "dockerfile") && ch === "#")
    ) {
      push("cmt", text.slice(i));
      break;
    }

    // Quoted strings (double, single, backtick)
    if (ch === '"' || ch === "'" || (ch === "`" && (lang === "go" || lang === "ts"))) {
      const quote = ch;
      let j = i + 1;
      while (j < n) {
        const c = text[j];
        if (c === "\\" && quote !== "`") {
          j += 2;
          continue;
        }
        if (c === quote) {
          j++;
          break;
        }
        j++;
      }
      const lit = text.slice(i, j);
      // JSON keys followed by ':'
      if (lang === "json" && /^\s*:/.test(text.slice(j))) {
        push("key", lit);
      } else {
        push("str", lit);
      }
      i = j;
      continue;
    }

    // Numbers
    if (ch >= "0" && ch <= "9") {
      const m = text.slice(i).match(NUM_RE);
      if (m) {
        push("num", m[0]);
        i += m[0].length;
        continue;
      }
    }

    // Words (keywords, types, function calls)
    if ((ch >= "A" && ch <= "Z") || (ch >= "a" && ch <= "z") || ch === "_") {
      const m = text.slice(i).match(WORD_RE);
      if (m) {
        const word = m[0];
        const after = text[i + word.length];
        if (lang === "json" && (word === "true" || word === "false" || word === "null")) {
          push("kw", word);
        } else if (lang !== "json") {
          const kwSet = KEYWORDS[lang];
          if (kwSet.has(word) || (lang === "sql" && kwSet.has(word.toUpperCase())) || (lang === "dockerfile" && i === trimmedStart && kwSet.has(word.toUpperCase()))) {
            push("kw", word);
          } else if (after === "(") {
            push("fn", word);
          } else if (word[0] && word[0] >= "A" && word[0] <= "Z" && word.length > 1 && /[a-z]/.test(word)) {
            push("type", word);
          } else {
            push("plain", word);
          }
        } else {
          push("plain", word);
        }
        i += word.length;
        continue;
      }
    }

    push("plain", ch);
    i++;
  }
  return tokens;
}
