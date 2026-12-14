# Section 1 backend integration receipt

Implementation in place; focused identity checks passed. Owned files: new `engine/project_git_identities*.go`,
`api.go`, `sqlite_api.go`, `sqlite_schema.go`, `sqlite_store.go`,
`mcp_connections.go`. No main/execution/sqlite_commands changes.

Implemented snapshot contract:
`ProjectGitIdentitySnapshot{ProjectID string, DefaultID string, Identities []ProjectGitIdentityReference}`,
reference `{ID, Alias, CredentialVersion string}`; `Configured() bool`.
`captureProjectGitIdentities(ctx, projectID) (*ProjectGitIdentitySnapshot,error)`;
`resolveProjectGitIdentity(ctx, snapshot, alias) (string,error)`.
Nil means absent legacy/general; nonnil empty means admitted shared.

Parent integrated `turn.projectGit` and updated `engine/runner_reply_storage.go`
to use `existingProtectedCredentialsSQL` (includes MCP, runner replies and project identities).
This prevents Linux key regeneration when only Git identities remain.

HTTP routes are registered in api.go with exact section 1 DTOs and SQL gating.
Browser fixtures can use dev-only `KLM_DEV_SYNTHETIC_GIT_IDENTITIES=1`:
fixed tokens `klm-synthetic-github-alice` -> `synthetic-alice` and
`klm-synthetic-github-bob` -> `synthetic-bob`; every other token rejected, no network.
Release ignores the flag. This is explicit synthetic verification, no URL override.

Initial check was blocked by the then-missing `turn.projectGit` integration.
After parent integration, the HTTP fixture reached HTTPS enforcement because
httptest's default remote address is non-loopback. The fixture now explicitly
sets `RemoteAddr` to `127.0.0.1:12345`, matching its localhost request URL.
Production authentication and HTTPS enforcement are unchanged.

Focused check passed on Windows:
`go test -tags dev -run '^TestProjectGitIdentity' -count=1 .`
Result: `ok klm/engine 6.105s`. All six identity tests executed successfully.
Browser/live-credential and Linux runtime acceptance remain human checks.

Added focused checks (prefix `TestProjectGitIdentity`): public exact metadata DTO,
real router/auth gate/dev synthetic verifier, alias and token bounds, candidate
failure and test-no-write preservation, encrypted storage, durable nil/empty
snapshot distinction, frozen default/alias, replacement/removal revocation,
removed/restored project lifecycle, stale verification race, migration/idempotent
startup and existing-key inventory, stable-ID default promotion tie, fixed GitHub
verification URL/time/body/redirect bounds. No real credentials or provider calls.

Observed concurrent edits already moved synthetic verification into the dev-tag
file and removed its unused strings import; preserved those changes. Only the
test fixture was adjusted afterward (auth bypass is captured at clientAuth
construction, so it must be reconstructed to test the auth gate).
