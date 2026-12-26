<picture>
<source media="(prefers-color-scheme: dark)" srcset="https://static.diffotter.example/review/review-hero-attention-dark.png">
<img src="https://static.diffotter.example/review/review-hero-attention-light.png" alt="" width="360">
</picture>

## Needs attention: 2 open findings

**octo/example PR #42** at `a94f3c2d88b1`.

> [!CAUTION]
> **Risk: High, score 11.** 1 error finding; 1 warning finding; 2 sensitive paths touched; 1 database/SQL file; 1 binary file skipped.
>
> **Coverage incomplete.** 3 of 5 files analyzed, 2 skipped. Skipped: `assets/logo.png` (binary file); `docs/old.md` (deleted file).

## Findings

Run `/diffotter explain <id>` with any finding ID for its stored evidence. Findings are advisory; DiffOtter never approves or merges.

### 1. Error in security at [`internal/auth/token.go:1`](<https://github.com/octo/example/blob/1111111111111111111111111111111111111111/internal/auth/token.go#L1>)

token compared with == (`f_1`, old side)

```diff
 package auth
+// TODO: handle expiry
 var token = 1
```

### 2. Warning in correctness at [`internal/auth/token.go:2`](<https://github.com/octo/example/blob/a94f3c2d88b1e60722c3481a95d11e8f7b02c410/internal/auth/token.go#L2>)

handle expiry (`f_2`)

1 finding suppressed by policy; 1 finding dismissed by a reviewer.

## What changed

**5 files changed, +3 / -1 across 4 areas.**

| Area | Change | Files |
| --- | --- | --- |
| Data and migrations | 1 file, +1, 1 migration file | `0021_expiry.sql` |
| Runtime and core | 1 file, +1, 2 findings, 1 sensitive path | `token.go` |
| Tests | 1 file, +1, 1 sensitive path | `token_test.go` |
| Docs, config and assets | 2 files, -1, 1 binary file | `logo.png`, `old.md` |

<details>
<summary>Files and review scope (5 files)</summary>

Compared `111111111111` to `a94f3c2d88b1`. 3 of 5 files analyzed, 2 skipped.

**Data and migrations**

- `internal/store/migrations/0021_expiry.sql` (added, +1) [migration]

**Runtime and core**

- `internal/auth/token.go` (modified, +1, 2 findings) [sensitive]

**Tests**

- `internal/auth/token_test.go` (modified, +1) [test, sensitive]

**Docs, config and assets**

- `assets/logo.png` (modified) [binary]
- `docs/old.md` (deleted, -1)

</details>

<details>
<summary>Review identity and policy</summary>

- Base: `1111111111111111111111111111111111111111`
- Head: `a94f3c2d88b1e60722c3481a95d11e8f7b02c410` (reviewed)
- Run: `completed`, verdict `needs_attention`
- Policy: `local-review-v1` (built-in)
</details>

<!-- diffotter:run=run_1:head=a94f3c2d88b1e60722c3481a95d11e8f7b02c410 -->
