# Project Git identities — implementation plan

## 1. Protect credentials and publish the settings contract

Add an engine-owned project identity table through SQLite startup migrations. Store metadata separately from the encrypted token in the record; reuse Windows DPAPI and the Linux private AES-GCM key. Include this table in existing-key detection. Validate aliases (1–40 ASCII letters, digits, `_`, `-`, starting with an alphanumeric; unique case-insensitively per project). Use stable IDs and change the credential version on replacement. Make first registration, replacement, explicit default change, and remove/default reassignment transactional. Removing the default promotes the oldest remaining entry (stable ID tie); removing the last entry restores shared mode for new work. Project removal follows registered project identity and disables access while removed.

Add paired-client project endpoints under `/api/projects/{id}/git-identities`:

| Request | Body | Success |
|---|---|---|
| `GET` | — | `{identities: GitIdentity[]}` |
| `POST /test` | `{token}` or `{identityId}` | `{login}` |
| `POST` | `{alias,token,makeDefault?}` | Updated list, 201 |
| `PATCH /{identityId}` | `{token?,alias?,makeDefault?}` | Updated list |
| `DELETE /{identityId}` | — | Updated list |

`GitIdentity` is `{id,alias,login,isDefault}`. Never return token bytes, prefix, ciphertext, or verifier details. Save/replacement validate via fixed `https://api.github.com/user` before writing; bound input, time, response and redirects. Successful testing proves the account, not repository access. `POST /test` never changes a row. Invalid candidates, transport errors and stale replacements cannot overwrite an identity. Use an injectable verifier in same-process tests only, not a configurable production endpoint.

Backend contract: `ProjectGitIdentitySnapshot` contains project ID, mode (an empty identities list is shared), default and alias-to-(stable ID, credential version) references only. `(*app).captureProjectGitIdentities(ctx, projectID)` captures a consistent project list; `(*app).resolveProjectGitIdentity(ctx, snapshot, alias)` returns only the exact selected token or an explicit error if stale/unavailable. Empty alias means captured default. Copies of the shared capture must remain distinguishable from a missing legacy capture in durable records.

**Done:** transactional metadata invariants, candidate failure preserves saved credentials, and all public responses contain metadata only.

## 2. Route managed native commands through an identity-scoped launch

Project a nonsecret/ref-only context and short-lived authenticated loopback authority into native process environments. Put private `gh` and `git` executables first on process PATH, with the real binaries resolved before projection; Windows must use `.exe` entrypoints so PowerShell, cmd and native subprocesses agree. Reuse the engine executable for the shim entrypoints and private transport; do not add a remote service or place tokens in wrappers, scripts, snapshots or argv. Use `KLM_GIT_IDENTITY=<alias>` on one command/subprocess (PowerShell: child script or an explicit `klm-git-identity <alias> gh|git ...` launcher). Alias is resolved only in the captured project, never by CWD or caller-supplied project ID. Document how to discover aliases without revealing credentials.

In configured mode, resolve credentials at command launch only; start real `gh` with a clean process-only token for github.com and a dedicated isolated empty config context. Refuse token-printing and mutable account-management commands. Git uses an engine helper only for HTTPS `github.com`; reset credential helper precedence, disable interactive fallback and account-store writes, and strip ambient auth/trace/config injections. Keep Git origin/remotes and machine/repository files untouched. Preserve unrelated local Git workflows. The helper answers Git's private pipe, never shell/model output; ordinary command output must not echo the selected token. Shared projects retain today’s environment and normal executables. No ambient fallback on missing, stale, invalid or insufficient selected credentials. Managed execution is not a same-user sandbox.

**Done:** deterministic fixtures prove concurrent defaults/aliases, GitHub HTTPS scoping, explicit failure and no source/state mutation.

## 3. Carry nonsecret capture to each owner

At normal session turn dispatch capture by `Session.ProjectID` (main/side). Pi/Codex use `interactive.go`; project after existing `runtimeEnvironment`/skills projection. OpenCode uses `opencode_interactive.go`; project after its isolated config environment and preserve auth-independent profile behavior. Ensure Codex shell environment passes required shim keys. Include capture in runtime-reuse decisions or make configured native servers turn-owned; continuation keeps existing native identity, not an old environment. Give owned subagents their parent's capture (and their own process scope); no change to delegation or Library policies.

At graph-run admission capture by run project. Agent activations and graph terminal children consume it; any engine-managed network Git in graph paths follows the same owner. Keep graph containment and choice semantics. At runner admission capture by registered project, not `workspace.Path`: retain project capture through preparation, workers/Teams and resumed turns. `runner_jobs.go` must bind `shell_start` to its turn's existing capture, preserve the scope across wait/output/continuation, and persist only nonsecret references. Independent MCP processes keep their existing scopes. Werbert uses runner provenance already; change it only if an actual integration gap requires it.

New normal turns and newly admitted runs use the current configuration. Steering, children, running graphs and shell jobs retain their admitted aliases/default. Replacement/removal revokes the old version for subsequent commands: a previously launched command may finish with its already selected token; later resolutions of the revoked version fail explicitly, never switch account or enter shared mode. Legacy captures without identity data resolve at the first new admission, never masquerade as an explicitly frozen empty capture. Engine restart must not serialize secrets or convert unresolved configured work to shared.

**Done:** every listed process launch has a project-owner route (or a proven non-network setup-only exemption); jobs and continuations do not retarget on settings changes or custom working directory.

## 4. Integrate the existing UI and record evidence

Add Git identities to `clients/desktop/src/features/projects/ProjectSettingsDialog.tsx` using its established settings navigation and primitives. Use loading/empty/error states, alias/default badge, account from verification, masked candidate input, explicit Save/Replace/Test/Set default/Remove with confirmation. Keep failed drafts and in-dialog navigation state without persisting raw tokens to ordinary browser storage; clear secret on save or close. Retain project scoping during navigation and in-flight responses.

Run the smallest relevant Go and TypeScript checks and focused deterministic execution tests. Browser specialist tests a disposable dev engine with real settings API and synthetic verification, captures evidence, and retests only confirmed fixes. No installed engine/VPS restart or real credential reads. Update product, engine operations and runner API documentation; report actual evidence and live credential checks remaining.
