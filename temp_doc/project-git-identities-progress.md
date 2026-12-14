# Project Git identities — delivery evidence

Implementation and checks are in the local working tree. Plan: [project-git-identities-implementation-plan.md](project-git-identities-implementation-plan.md). Public API, operation syntax, authentication scope and lifecycle: [engine operations](../engine/README.md#project-git-identities). Runner contract: [prepared participants](../engine/RUNNER_API.md#prepared-participants-and-initial-cwd).

## Delivered

- Existing Project settings dialog: multiple aliases, verified account, masked token input, candidate/saved test, default selection, replacement and confirmed removal.
- SQLite schema 7: encrypted credential records; request validation and metadata-only responses. A failed replacement leaves the saved credential intact. Windows DPAPI and the existing private Linux AES-GCM key are reused.
- Process-local `gh` and Git launchers, default or explicit alias (`klm-git-identity <alias> gh|git …`). Capture follows the registered project through ordinary main/side turns, Pi/OpenCode/Codex, owned subagents, graph agents/terminal and external runner/Teams jobs. Continuing work retains references; new command launches fail explicitly on revoked versions. No Werbert changes were needed.
- Unconfigured projects preserve shared authentication. Configured managed commands do not fall back to shared credentials. This does not isolate unrestricted programs running under the same OS user.

## Checks

- `go test -tags dev -run '^Test(ProjectGit|RunnerGitIdentityDurableContext|RunnerColdReplyReconciliation)' -count=1 -v .` passed on Windows. It covers API/storage, synthetic concurrent accounts and failure, reference-only durable runner/job context, shared and unavailable credentials, and Codex shell-policy validation. Native Git was exercised against an isolated local repository with the actual private helper, no network.
- Linux amd64 release build (`CGO_ENABLED=0`) passed; Linux execution was not exercised.
- `npx tsc --noEmit` passed in `clients/desktop`.
- Playwright exercised the actual settings components and Go API handlers with disposable SQLite and a synthetic dev verifier. Empty and populated layouts, masking, alias validation, verified accounts, saved-token test, default/removal and draft behavior passed. Section navigation initially remounted the draft; the fix passed targeted retesting, including successful replacement and a cleared token input. No duplicate-key warning remained. An additional fixture 404 was not identified.
- Browser artifacts: [empty](git-identities-empty.png), [list](git-identities-list.png), [replacement retest](git-identities-replacement-retest.png). Scripts: `git-identities-browser.cjs`, `git-identities-replacement-retest.cjs`. The settings fixture does not exercise the full application shell or production authentication middleware; HTTP authentication was checked in the focused Go contract test.

## Human acceptance

On an isolated engine with two authorized GitHub tokens, confirm `gh api user` with the default and explicit alias, then confirm Git HTTPS access against repositories with different account permissions and check that a rejected credential does not fall back. Exercise real Pi, OpenCode and Codex shell launches, graph terminal and runner/Teams continuation in the installed environment as appropriate. Full desktop/Tauri browser navigation and Linux runtime behavior remain unverified. No real GitHub credential, installed engine, VPS or deployment was used for validation.
