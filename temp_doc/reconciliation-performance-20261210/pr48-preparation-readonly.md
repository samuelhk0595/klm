# PR48 preparation — bounded read-only diagnosis

Observed 2026-12-10 22:12:52–22:13:59Z, after performance release01. Evidence: `pr48-preparation-readonly.json`.

## Finding: concrete pre-admission state-machine trap

Original run `dffb35433f6cd5c6e87c1d712a343663` remains Preparing rev9, updated 20:38:41.977517997Z. **It is not waiting for a missing participant capture.**

- Environment bound; automation workspace_ready=true, execution_admitted=false.
- All four saved preparations across both stages contain results, and all four original KLM operation receipts are `recorded` with results. No capture content was exported.
- Current stage `1fe2654b-72bc-4dc2-967d-ac1a69d8edad` already has visit_index=0.
- Authoritative team instance `411e966139864fefe507194800dbc687` is **Working, permit=false (DB permit=0), rev2**, not Queued. All three participants remain prepared, with empty work/session IDs; no rounds, no team operation rows, and no original leader `team-work-622cd01a6ac5fdf80a87d8490d6aa558` Runner receipt.
- The stage's frozen team object says Preparing; that is not the authoritative live instance state.

Local Werbert source identifies a sufficient explanation for indefinite non-admission:

1. `engine/internal/engine/foreman_blueprint_run_lifecycle.go:327–330`: Blueprint reconciliation calls `refreshTeam` before its group/read projection.
2. `foreman_team_runtime.go:680–694`: refresh skips participants with empty WorkID, so a never-admitted team can reach the projection without work reads.
3. `foreman_team_runtime.go:812–829`: Blueprint-team projection unconditionally assigns `current.State = "Working"` (absent conclusion/attention/uncertainty/cancellation), without preserving an unpermitted Queued state.
4. `foreman_team_runtime.go:329–362`: `advanceTeam` only normalizes unpermitted Preparing/Recovering to Queued. An unpermitted Working instance skips that normalization.
5. `foreman_team_runtime.go:400–404`: `acquireTeamPermit` returns without action when state != Queued; caller then returns because permit is still false. No leader work operation is created.
6. `foreman_blueprint_run_lifecycle.go:460–468`: with zero works and team Working, run projection remains Preparing rather than Queued/Running.

Thus the observed persisted tuple is a self-sustaining **logic gate**, not evidence of a currently blocked capture HTTP call or capacity wait. A race where Blueprint refresh precedes permit acquisition can produce this tuple. The historical ordering itself was not traced, so that origin remains an inference; the present admission guard mismatch is directly supported by DB + source.

## Runtime refresh

- Running `/proc` binaries match both supplied release01 SHA256 hashes exactly; KLM PID 2150495, Werbert PID 2150734.
- All 265 ordinary sessions are idle/error; all 73 Runner executions terminal (62 native_completed, 8 cancelled, 3 interrupted).
- All 346 Runner jobs terminal; all 1,196 Runner calls replied/mcp_replied (full grouped query, not only initial 1,000-row sample).
- Native-session table's indexed status is empty for all 254 records, so it alone cannot prove native process drainage. Process-name inspection showed no obvious harness child of the two daemons; this is not a drainage attestation.
- Initial `systemctl show klm/werbert` names did not identify both daemon units correctly; do not interpret MainPID=0 there as stopped services. `/proc` confirmation is authoritative for the inspected executable hashes.

## Scope / handoff

No implementation, business mutation, POST/API request, recovery, retry, cancellation, service action, or worktree/captured-definition modification. SSH enforced StrictHostKeyChecking=yes, BatchMode=yes, IdentitiesOnly=yes. SQLite connections used mode=ro and short busy timeouts; remote commands had 15–20 second outer bounds. No pairing credentials, prompts, capture bodies, or process argument strings exported. Residual awareness inclusion scan was not investigated.

Parent follow-up: distinguish preservation of pre-admission team state during refresh from any explicitly authorized reconciliation of this already-persisted instance. This task did neither. No lock/goroutine trace was collected; additional concurrent performance issues are not excluded. Diagnosis used source inspection and bounded metadata queries, not tests or behavioral mutation.
