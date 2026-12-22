## Summary

- What changed and why.
- Any migration, OpenAPI, CLI, or compatibility impact.

## Verification

- [ ] `just check` passes (gofmt, vet, golangci-lint, tests, build).
- [ ] `pnpm --dir web run typecheck && pnpm --dir web run lint && pnpm --dir web run build` passes (if `web/` changed).
- [ ] `web/src/api/schema.d.ts` regenerated via `pnpm --dir web run gen:api` (if `api/openapi.yaml` changed).
- [ ] Postgres integration tests run and skipped cases noted (if store/worker/API changed).
- [ ] No private source, secrets, or live credentials added to code, tests, or fixtures.
- [ ] Docs, `CHANGELOG.md`, and `docs/HANDOFF.md` updated as applicable.

## Notes

- Shadow-mode guarantee: Mira remains the sole live GitHub publisher unless explicitly authorized and enabled.
