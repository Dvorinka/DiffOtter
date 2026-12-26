<img src="https://static.diffotter.example/review/review-hero-light.png#gh-light-mode-only" alt="" width="360">
<img src="https://static.diffotter.example/review/review-hero-dark.png#gh-dark-mode-only" alt="" width="360">

## Coverage incomplete: no actionable findings in analyzed files

**octo/example PR #42** at `a94f3c2d88b1`. Partial coverage is not a clean review or approval.

**Risk: Low (Level 2, score 2).** 2 code files changed with 0 test files in this snapshot.

> **Coverage incomplete.** 2 of 4 files analyzed, 2 skipped. Skipped: `assets/logo.png` (binary file); `docs/old.md` (deleted file).

> **Test gap.** 2 code files changed with no test file updates in this snapshot.

## What changed

**4 files changed, +2 / -1 across 3 responsibilities.**

| Responsibility | Change | Signals | Files |
| --- | --- | --- | --- |
| Data and migrations | 1 file, +1 | 1 migration file | `internal/store/migrations/0021_expiry.sql` |
| Runtime and core | 1 file, +1 | 1 sensitive path | `internal/auth/token.go` |
| Docs, config and assets | 2 files, -1 | 1 binary file | `assets/logo.png`, `docs/old.md` |

<details>
<summary>Files and review scope (4 files, grouped by responsibility)</summary>

Compared `111111111111` to `a94f3c2d88b1`. 2 of 4 files analyzed, 2 skipped.

**Data and migrations**

- `internal/store/migrations/0021_expiry.sql` (added, +1) [migration]

**Runtime and core**

- `internal/auth/token.go` (modified, +1) [sensitive]

**Docs, config and assets**

- `assets/logo.png` (modified) [binary]
- `docs/old.md` (deleted, -1)

</details>

<details>
<summary>Review identity and policy</summary>

- Base: `1111111111111111111111111111111111111111`
- Head: `a94f3c2d88b1e60722c3481a95d11e8f7b02c410` (reviewed)
- Run: `completed`, verdict withheld because coverage is partial, not a clean review
- Policy: `local-review-v1` (built-in)
</details>

<!-- diffotter:run=run_1:head=a94f3c2d88b1e60722c3481a95d11e8f7b02c410 -->
