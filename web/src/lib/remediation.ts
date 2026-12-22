export interface RemediationGuidance {
  title: string;
  summary: string;
  safeExample: string;
}

export function getRemediationGuidance(finding: {
  category: string;
  message: string;
}): RemediationGuidance | null {
  const msg = finding.message.toLowerCase();
  const cat = finding.category.toLowerCase();

  if (msg.includes("insecureskipverify") || msg.includes("rejectunauthorized") || msg.includes("verify=false") || msg.includes("tls verification")) {
    return {
      title: "Restore TLS certificate verification",
      summary: "Keep certificate verification enabled and pin a custom CA pool when communicating with internal or self-signed endpoints.",
      safeExample: "TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}",
    };
  }
  if (msg.includes("sql query") || (msg.includes("string concatenation") && msg.includes("sql"))) {
    return {
      title: "Use parameterized SQL queries",
      summary: "Pass user input as positional bind parameters so the database driver separates SQL syntax from untrusted values.",
      safeExample: 'rows, err := db.Query("SELECT id FROM users WHERE email = $1", email)',
    };
  }
  if (msg.includes("defer inside loop")) {
    return {
      title: "Close resources per iteration",
      summary: "Wrap the loop body in a helper function (or close explicitly at loop end) so file descriptors release promptly.",
      safeExample: "for _, id := range ids {\n  if err := processFile(id); err != nil { return err }\n}",
    };
  }
  if (msg.includes("http.client") && msg.includes("timeout")) {
    return {
      title: "Configure an explicit HTTP timeout",
      summary: "Always set Timeout (and Transport Dial/TLS timeouts) so stalled upstream sockets cannot exhaust worker goroutines.",
      safeExample: "client := &http.Client{Timeout: 15 * time.Second}",
    };
  }
  if (msg.includes("listenandserve") && msg.includes("timeout")) {
    return {
      title: "Use http.Server with read/write timeouts",
      summary: "Replace bare http.ListenAndServe with an http.Server struct specifying ReadHeaderTimeout, ReadTimeout, and WriteTimeout.",
      safeExample: "srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}",
    };
  }
  if (msg.includes("if err != nil") || msg.includes("swallows the error")) {
    return {
      title: "Return or handle the error explicitly",
      summary: "Propagate errors with context or log/record them deliberately so failures cannot look like successful execution.",
      safeExample: 'if err != nil {\n  return fmt.Errorf("sync users: %w", err)\n}',
    };
  }
  if (cat === "secret" || msg.includes("token") || msg.includes("private key") || msg.includes("credential")) {
    return {
      title: "Move credentials to runtime configuration",
      summary: "Read secrets from environment variables or a secret manager and rotate any real credential that entered Git history.",
      safeExample: 'token := os.Getenv("SERVICE_API_TOKEN")',
    };
  }
  if (msg.includes("dangerouslysetinnerhtml")) {
    return {
      title: "Render text safely or sanitize HTML",
      summary: "Prefer standard JSX text interpolation; if HTML is required, sanitize with DOMPurify using a strict allowlist.",
      safeExample: "<section>{plainTextContent}</section>",
    };
  }
  if (msg.includes("innerhtml")) {
    return {
      title: "Use textContent instead of innerHTML",
      summary: "Assign untrusted strings via textContent or safe DOM APIs to prevent cross-site scripting.",
      safeExample: "el.textContent = raw;",
    };
  }
  if (msg.includes("eval") || msg.includes("new function")) {
    return {
      title: "Avoid dynamic code evaluation",
      summary: "Replace eval()/new Function() with JSON.parse, explicit lookup maps, or a constrained expression parser.",
      safeExample: "const data = JSON.parse(raw);",
    };
  }
  if (msg.includes("0777")) {
    return {
      title: "Apply least-privilege file permissions",
      summary: "Restrict file modes to owner read/write (0600) for private data or 0750 for private directories.",
      safeExample: "os.Chmod(path, 0o600)",
    };
  }
  if (msg.includes("debugger") || msg.includes("set_trace") || cat === "debug-leftover") {
    return {
      title: "Remove debug breakpoint statement",
      summary: "Strip interactive debugger calls before merging so production bundles and scripts never pause execution.",
      safeExample: "// remove debugger / pdb.set_trace() before commit",
    };
  }
  if (msg.includes("unpinned") || (cat === "workflow" && msg.includes("uses"))) {
    return {
      title: "Pin GitHub Action to a full commit SHA",
      summary: "Reference a 40-character immutable commit SHA with a version comment to guard against moving-tag supply-chain changes.",
      safeExample: "- uses: actions/checkout@11d5960a326750d5838078e36cf38b85af677262 # v4",
    };
  }
  if (msg.includes("expression") && (msg.includes("run") || msg.includes("workflow") || msg.includes("github.event"))) {
    return {
      title: "Pass event fields via env variables",
      summary: "Bind untrusted GitHub event fields to env: and quote \"$VAR\" inside run: blocks to prevent shell injection.",
      safeExample: 'env:\n  PR_TITLE: ${{ github.event.pull_request.title }}\nrun: printf "%s\\n" "$PR_TITLE"',
    };
  }
  if (msg.includes(":latest")) {
    return {
      title: "Pin base image tag or digest",
      summary: "Replace floating :latest tags with an explicit minor version or immutable sha256 digest for reproducible builds.",
      safeExample: "FROM alpine:3.21",
    };
  }
  if (msg.includes("user root")) {
    return {
      title: "Run container as a non-root user",
      summary: "Create an unprivileged system user and switch to it before the entrypoint to shrink container blast radius.",
      safeExample: "RUN adduser -D -u 10001 app\nUSER app",
    };
  }
  if (msg.includes("curl") && msg.includes("| sh")) {
    return {
      title: "Verify downloaded scripts before execution",
      summary: "Download artifacts explicitly, verify a pinned SHA-256 checksum, and avoid piping remote URLs straight into a shell.",
      safeExample: "curl -fsSLO https://example.com/tool.tar.gz && sha256sum -c tool.tar.gz.sha256",
    };
  }
  if (msg.includes("drop table") || msg.includes("truncate") || msg.includes("delete from")) {
    return {
      title: "Guard destructive SQL migration",
      summary: "Stage destructive drops behind expand/contract migrations, add WHERE clauses for targeted deletes, and verify backups first.",
      safeExample: "DELETE FROM sessions WHERE expires_at < NOW();",
    };
  }
  if (msg.includes("context.background()") || msg.includes("context.todo()")) {
    return {
      title: "Propagate the incoming context",
      summary: "Pass the caller's ctx into database, HTTP, and RPC calls so cancellation and deadlines propagate cleanly.",
      safeExample: "rows, err := db.QueryContext(ctx, \"SELECT 1\")",
    };
  }
  if (msg.includes("time.after()")) {
    return {
      title: "Reuse a timer inside loops",
      summary: "time.After allocates a timer that stays alive until it expires; stop and reset a single time.NewTimer per loop.",
      safeExample: "timer := time.NewTimer(time.Second)\ndefer timer.Stop()",
    };
  }
  if (msg.includes("rows.err()") || msg.includes(".next() without checking")) {
    return {
      title: "Check rows.Err() after iterating",
      summary: "A loop over sql.Rows exits early on network or scan errors; return rows.Err() so truncated reads never look complete.",
      safeExample: "for rows.Next() {\n  ...\n}\nif err := rows.Err(); err != nil {\n  return err\n}",
    };
  }
  if (msg.includes("shell=true")) {
    return {
      title: "Pass subprocess arguments as a list",
      summary: "Avoid shell=True so untrusted values cannot inject shell commands.",
      safeExample: "subprocess.run([\"git\", \"status\"], check=True)",
    };
  }
  if (msg.includes("yaml.load()")) {
    return {
      title: "Use yaml.safe_load()",
      summary: "yaml.load without SafeLoader can instantiate arbitrary Python objects.",
      safeExample: "data = yaml.safe_load(raw)",
    };
  }
  if (msg.includes("pickle.load")) {
    return {
      title: "Replace pickle with a safe data format",
      summary: "Unpickling untrusted bytes executes arbitrary code; prefer JSON or validated schemas.",
      safeExample: "data = json.loads(raw)",
    };
  }
  if (msg.includes("bare `except:`")) {
    return {
      title: "Catch a specific exception type",
      summary: "Bare except traps KeyboardInterrupt and SystemExit; catch Exception or a narrower error class.",
      safeExample: "except ValueError as err:\n    handle(err)",
    };
  }
  if (msg.includes("cors sets access-control-allow-origin")) {
    return {
      title: "Use an explicit CORS origin allowlist",
      summary: "Wildcard * cannot safely be paired with credentialed requests; reflect only validated origins.",
      safeExample: "if allowedOrigins[origin] {\n  w.Header().Set(\"Access-Control-Allow-Origin\", origin)\n}",
    };
  }
  if (msg.includes("tls") && (msg.includes("minversion") || msg.includes("versionssl30") || msg.includes("versiontls10") || msg.includes("versiontls11"))) {
    return {
      title: "Enforce TLS 1.2 or newer",
      summary: "SSLv3, TLS 1.0, and TLS 1.1 are deprecated and vulnerable to downgrade attacks; set MinVersion to tls.VersionTLS12.",
      safeExample: "cfg := &tls.Config{MinVersion: tls.VersionTLS12}",
    };
  }
  if (msg.includes("exec.command") || msg.includes("shell command")) {
    return {
      title: "Avoid shell interpolation in exec.Command",
      summary: "Invoke the target binary directly with separate argument strings instead of passing concatenated text to sh -c.",
      safeExample: 'cmd := exec.CommandContext(ctx, "git", "status", "--short")',
    };
  }
  if (msg.includes("template literal interpolation") && msg.includes("sql")) {
    return {
      title: "Parameterize JS/TS SQL queries",
      summary: "Never interpolate untrusted variables into SQL template literals; use positional placeholders or your query builder's bind API.",
      safeExample: "await db.query('SELECT id FROM users WHERE email = $1', [email]);",
    };
  }
  if (msg.includes("format! interpolation") && msg.includes("sql")) {
    return {
      title: "Bind parameters in Rust SQL queries",
      summary: "Pass dynamic values via query().bind(val) instead of interpolating them into format!(...) SQL strings.",
      safeExample: 'sqlx::query("SELECT id FROM users WHERE email = $1").bind(&email)',
    };
  }
  if (msg.includes("privileged") || msg.includes("allowprivilegeescalation")) {
    return {
      title: "Drop container privilege escalation",
      summary: "Run Kubernetes containers unprivileged with allowPrivilegeEscalation: false unless a narrow kernel capability is required.",
      safeExample: "securityContext:\n  privileged: false\n  allowPrivilegeEscalation: false",
    };
  }
  if (msg.includes("write-all")) {
    return {
      title: "Scope GitHub Actions permissions",
      summary: "Replace permissions: write-all with explicit least-privilege scopes such as contents: read.",
      safeExample: "permissions:\n  contents: read",
    };
  }
  return null;
}
