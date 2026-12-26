<picture>
<source media="(prefers-color-scheme: dark)" srcset="https://static.diffotter.example/review/review-hero-attention-dark.png">
<img src="https://static.diffotter.example/review/review-hero-attention-light.png" alt="" width="360">
</picture>

## Needs attention: 12 open findings

**acme/platform PR #86** at `9f5edfb0c9d3`.

> [!CAUTION]
> **Risk: Critical (Level 5, score 14).** 6 error findings; 6 warning findings; 5 sensitive paths touched; 1 database/SQL file.

**Coverage:** 24 of 24 files analyzed; 2 test files updated.

## Findings

Run `/diffotter explain <id>` with any finding ID for its stored evidence. Findings are advisory; DiffOtter never approves or merges.

### 1. Error in correctness at [`internal/api/service01.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/api/service01.go#L11>)

Synthetic finding 2: verify error handling before merging. (`f_large_2`)

```diff
 package service
+// bounded change 01
 var ready = true
```

### 2. Error in reliability at [`internal/api/service05.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/api/service05.go#L11>)

Synthetic finding 6: verify error handling before merging. (`f_large_6`)

```diff
 package service
+// bounded change 05
 var ready = true
```

### 3. Error in reliability at [`internal/auth/service02.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/auth/service02.go#L11>)

Synthetic finding 3: verify error handling before merging. (`f_large_3`)

```diff
 package service
+// bounded change 02
 var ready = true
```

### 4. Error in security at [`internal/runtime/service00.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/runtime/service00.go#L11>)

Synthetic finding 1: verify error handling before merging. (`f_large_1`)

<details>
<summary>Suggested fix: Guard the index</summary>

Check the index before reading the service state.

```diff
--- a/internal/runtime/service00.go
+++ b/internal/runtime/service00.go
@@ -10,2 +10,3 @@
 package service
+if idx < len(items) {
 var ready = true
```
</details>

### 5. Error in correctness at [`internal/runtime/service04.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/runtime/service04.go#L11>)

Synthetic finding 5: verify error handling before merging. (`f_large_5`)

### 6. Error in security at [`internal/store/service03.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/store/service03.go#L11>)

Synthetic finding 4: verify error handling before merging. (`f_large_4`)

### 7. Warning in security at [`internal/api/service09.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/api/service09.go#L11>)

Synthetic finding 10: verify error handling before merging. (`f_large_10`)

### 8. Warning in security at [`internal/auth/service06.go:11`](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/auth/service06.go#L11>)

Synthetic finding 7: verify error handling before merging. (`f_large_7`)

<details>
<summary>More findings (4)</summary>

- **Warning in correctness (`f_large_11`):** Synthetic finding 11: verify error handling before merging at `internal/auth/service10.go:11` ([open line](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/auth/service10.go#L11>)).
- **Warning in reliability (`f_large_9`):** Synthetic finding 9: verify error handling before merging at `internal/runtime/service08.go:11` ([open line](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/runtime/service08.go#L11>)).
- **Warning in correctness (`f_large_8`):** Synthetic finding 8: verify error handling before merging at `internal/store/service07.go:11` ([open line](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/store/service07.go#L11>)).
- **Warning in reliability (`f_large_12`):** Synthetic finding 12: verify error handling before merging at `internal/store/service11.go:11` ([open line](<https://github.com/acme/platform/blob/9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6/internal/store/service11.go#L11>)).
</details>

## Pre-merge checks

- **Error:** Linked issue. No linked issue found.
- **Skipped:** PR title requirements. No pull request metadata is available for this local run.
- **Pass:** Tests updated. 2 test files changed.

## What changed

**24 files changed, +25 across 5 areas.**

| Area | Change | Files |
| --- | --- | --- |
| Data and migrations | 1 file, +1, 1 migration file | `0042_review_scope.sql` |
| API and interfaces | 5 files, +5, 3 findings | `service01.go`, `service05.go`, +3 more |
| Runtime and core | 15 files, +15, 9 findings, 5 sensitive paths | `service02.go`, `service06.go`, +13 more |
| Tests | 2 files, +2 | `service00_test.go`, `service01_test.go` |
| Docs, config and assets | 1 file, +2 | `review-presentation.md` |

<details>
<summary>Files and review scope (24 files)</summary>

Compared `111111111111` to `9f5edfb0c9d3`. 24 of 24 files analyzed.

**Data and migrations**

- `internal/store/migrations/0042_review_scope.sql` (added, +1) [migration]

**API and interfaces**

- `internal/api/service01.go` (modified, +1, 1 finding)
- `internal/api/service05.go` (modified, +1, 1 finding)
- `internal/api/service09.go` (modified, +1, 1 finding)
- `internal/api/service13.go` (modified, +1)
- `internal/api/service17.go` (modified, +1)

**Runtime and core**

- `internal/auth/service02.go` (modified, +1, 1 finding) [sensitive]
- `internal/auth/service06.go` (modified, +1, 1 finding) [sensitive]
- `internal/auth/service10.go` (modified, +1, 1 finding) [sensitive]
- `internal/auth/service14.go` (modified, +1) [sensitive]
- `internal/auth/service18.go` (modified, +1) [sensitive]
- `internal/runtime/service00.go` (modified, +1, 1 finding)
- `internal/runtime/service04.go` (modified, +1, 1 finding)
- `internal/runtime/service08.go` (modified, +1, 1 finding)
- `internal/runtime/service12.go` (modified, +1)
- `internal/runtime/service16.go` (modified, +1)
- `internal/store/service03.go` (modified, +1, 1 finding)
- `internal/store/service07.go` (modified, +1, 1 finding)
- `internal/store/service11.go` (modified, +1, 1 finding)
- `internal/store/service15.go` (modified, +1)
- `internal/store/service19.go` (modified, +1)

**Tests**

- `internal/runtime/service00_test.go` (modified, +1) [test]
- `internal/runtime/service01_test.go` (modified, +1) [test]

**Docs, config and assets**

- `docs/review-presentation.md` (added, +2)

</details>

<details>
<summary>Review identity and policy</summary>

- Base: `1111111111111111111111111111111111111111`
- Head: `9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6` (reviewed)
- Run: `completed`, verdict `needs_attention`
- Policy: `local-review-v1` (built-in)
</details>

<!-- diffotter:run=run_1:head=9f5edfb0c9d34e1a2b3c4d5e6f708192a3b4c5d6 -->
