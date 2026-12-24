## Summary

- What changed and why.
- Any migration, OpenAPI, CLI, multi-forge, team-mode, or compatibility impact.

## Verification

- [ ] `just check` passes (gofmt, vet, golangci-lint, tests, build).
- [ ] `just test-db` passes with `-race` and zero skipped DB tests (if store/worker/API/migration changed).
- [ ] `just web-check` passes and `internal/webui/dist/` matches `web/dist/` (if `api/openapi.yaml` or `web/` changed).
- [ ] `env -u LD_LIBRARY_PATH bash web/scripts/qa_browser.sh` and `just qa-local` pass (if UI/behavior changed).
- [ ] `docsync check`, `actionlint`, and `git diff --check` pass.
- [ ] No private source, secrets, paid APIs, or live credentials added to code, tests, or fixtures.
- [ ] Docs, `CHANGELOG.md`, `docs/ROADMAP.md`, and `docs/HANDOFF.md` updated as applicable.

## Notes

- Shadow-mode guarantee: publishing remains disabled by default unless explicitly authorized and enabled per repository.
