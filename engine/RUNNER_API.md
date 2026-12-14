---
reviewed: false
last_revision: "2026-12-11T06:28:51Z"
---

# External runner protocol 1

Read when implementing an authenticated local application integration. The
Factory implementation is commissioned by the current user; this technical
contract does not establish human acceptance of the Factory specifications or UI.

## Ownership and storage

SQLite publication schema 6 adds the `runner_*` admission, input, operation,
application-call, request, generation, event and job ledgers. Ordinary sessions
keep their existing metadata and behavior. Runner technical sessions have
immutable `origin=external_runner`, integration/execution identity and
`runner_coordinator`, `runner_worker` or purpose-bound `runner_analysis` role. Public ordinary session routes,
subscriptions and projections exclude them. External adapters select the
application manifest positively and do not receive ordinary linked/general-agent,
graph or ordinary delegation tools. External roles capture YOLO without editing
personal defaults or saved Agent definitions.

The application owns business identity and objective assessment. KLM owns native
contexts, inclusion evidence, pending native requests, process domains and shell
jobs. Native completion is not objective success. External native transports are
retired after a turn; separate owned job domains can continue and wake the same
execution. Unknown starts/inclusion/effects are retained and never replayed to
manufacture success.

## Connection and HTTP

The existing per-user named pipe / Unix socket accepts read-only `discover` and
returns `{engine_id,api_port,runner_protocol,ready}`. It issues no code. Explicit
Connect uses existing `pair` and `/api/auth/pair`, then binds a stable integration
key through `POST /api/runner/connections`. Existing authentication remains intact.

Runner requests send the paired bearer credential, `X-KLM-Native: 1`,
`X-KLM-Read-Contract: 3`, `X-KLM-Engine-ID` and, after connection,
`X-KLM-Runner-ID`. The browser must not receive the credential or pairing code.
Mutations use bounded `operation_id` values. Reused operation identities with
different normalized targets/bodies conflict. A conversation key and Assignment
key independently prevent another execution when operation IDs change.

| Route under `/api/runner` | Contract |
| --- | --- |
| `GET /capabilities` | Protocol/engine identity, per-harness mechanisms and readiness diagnostics; probe evidence is distinct from complete runtime acceptance. |
| `POST /connections`; `GET /connections/{integrationId}` | Bind/reconnect stable key/identity; confirm current client binding. |
| `GET /projects/{projectId}/issue-field-organizations` | List active GitHub organization memberships visible to the project's default Git identity as `{organizations:[login,...]}`. |
| `GET /projects/{projectId}/issue-fields?organization={login}` | Verify the default identity's active membership and return `{organization,fields:[{id,name,options:[{id,name}]}]}` with lowercase organization and decimal-string IDs. |
| `POST /captures/validate` | Validate `{project_id,capture}` without admitting a conversation or model turn. |
| `POST /captures` | Retain an immutable participant preparation using its original operation receipt; no session or inference. See prepared work below. |
| `POST /conversations`; `POST /work` | Durable coordinator creation without inference, or asynchronous saved-Agent work admission. Return an immutable operation receipt with `result` containing the admitted execution. |
| `GET /conversations/{id}`; `GET /work/{id}` | Execution/capture, recent input ledger, exact request records, `attention_only`, `owned_jobs_running` and `unsettled_effects`. |
| `PATCH /conversations/{id}/configuration` | `{operation_id,expected_revision,capture}`; save desired capture, then apply a new generation only after drainage. Worker captures cannot be edited. |
| `POST /conversations/{id}/inputs`; `POST /work/{id}/inputs` | Attributed input `{operation_id,source_kind,source_id,mode,text,mentions?}`. Worker continuation is application input, not an interactive worker composer. |
| `GET /conversations/{id}/inputs?source_kind=…&source_id=…`; `GET /work/{id}/inputs?source_kind=…&source_id=…` | Exact durable source inclusion lookup, independent of recent-window size. |
| `DELETE /conversations/{id}/inputs/{inputId}` | Remove only an unclaimed queued human input. |
| `POST /conversations/{id}/stop`; `POST /work/{id}/cancel` | Exact observed turn or work cancellation. Receipt means requested; ordered execution events supply cessation or uncertainty. |
| `POST /work/{id}/resume` | Integration-owned, operation-receipted recovery of interrupted opted-in work, fenced to its exact revision/turn/session/generation. See interrupted-work admission below. |
| `POST /conversations/{id}/resume` | Explicit opt-in original-context coordinator recovery with additional exact execution/project/key fences. See [interrupted-conversation admission](#interrupted-conversation-admission). |
| `POST /groups/{instanceKey}/cancel` | `{operation_id,project_id}`; durably seal this integration/project instance before asynchronously draining admitted owners. Standard immutable operation receipt. |
| `GET /groups/{instanceKey}?project_id=...` | Current `{instance_key,project_id,cancel_requested,executions:[execution...]}`; includes all retained participant workers, not just workers known to the application before a lost response. |
| `POST /tool-calls/{callId}/admit` | Reserve an application effect before its transaction. Stop seals new admissions and waits for admitted effects. |
| `POST /tool-calls/{callId}/reply` | `{operation_id,result,is_error?}`; immutable application result, distinct from native inclusion. |
| `POST /requests/{requestId}/reply` | `{operation_id,answer}`; revalidate owning live callback and offered native schema/decisions before recording/delivering. |
| `GET /events?after=…`; `GET /updates` | Ordered retained events, exclusive decimal cursor, bounded count/bytes; SSE only wakes catch-up. |
| `GET /operations/{operationId}` | Original immutable receipt, not current execution status. |
| `GET /conversations/{id}/history`; `GET /work/{id}/history` | Existing bounded native history pages, newest tail by default; exclusive `before`/`after` ordinals. |
| `GET /conversations/{id}/content`; `GET /work/{id}/content` | Existing digest-bound native event chunks using `ordinal`, `digest`, `offset`. Optional `source_session_id` addresses a retained owned generation. |
| `GET /jobs/{jobId}/content` | Finalized retained command bytes, digest, byte offsets, base64 chunk and EOF. EOF is not execution success. |

Issue field discovery requires the paired client that owns the runner integration
and a nonremoved registered project. KLM uses its default Git identity for
bounded, read-only GitHub membership and Issue field requests. The repository
remote is not consulted. The fields request requires an explicit organization
selection; no repository, alias, or URL override is accepted. Credentials stay
in KLM; discovery starts no runner work and has no shared `gh` fallback.

Captures contain explicit harness/model/effort, assembled instructions, selection,
JSON-schema manifest and effective `yolo=true`. Saved-Agent work additionally
supplies exact `agent`, `source_uid`, `agent_revision` and task. Source adoption is
disabled for runner resolution: existing TOML bytes are preserved. Missing or
unavailable selections fail explicitly rather than being stripped.

New `POST /conversations` admissions may supply top-level
`recovery_policy:"resume_drained"`; omission preserves legacy recovery behavior.
Existing operation receipts and conversation-key bindings keep their retained
policy. Creation retries do not adopt older coordinators; use the explicitly
fenced [conversation recovery endpoint](#interrupted-conversation-admission).
Workers retain their immutable preparation's policy.

### Prepared participants and initial CWD

Project Git identities are owned by KLM Project settings. Preparation, direct
runner admission and subsequent jobs retain the registered `project_id`'s
identity capture, independent of initial CWD. An optional output-only
`project_git` record contains the captured project, default and versioned alias
references; an empty identity list explicitly captures shared mode. Integrators
neither select a project by changing the workspace nor supply credential data.
Managed `shell_start` commands use the captured default or the operation-local
`klm-git-identity <alias> gh|git …` launcher. Job continuations and cold resume
retain the original capture. Replacement/removal invalidates the referenced old
credential for new launches; active executions cannot silently rebind. Legacy
executions without a capture can capture at fresh turn admission, but automatic
cold recovery without a capture is blocked. See [Project Git identities](README.md#project-git-identities).

The positive `extensions` capability flags are
`immutable_participant_preparation`, `initial_cwd_workspace`,
`worker_input_lookup`, `resume_drained`, `instance_cancellation_fence` and
`cold_process_reconciliation`, plus `interrupted_work_resume` for explicit fenced
worker recovery and `interrupted_conversation_resume` for coordinator recovery and
explicit legacy policy adoption. `linked_worktree_binding` is explicitly `false`.
Applications using relaxed directory semantics must require
`initial_cwd_workspace:true` alongside the other extensions they need; an older
runner requiring linked worktrees needs a coordinated upgrade. These flags
describe implemented mechanisms, not runtime acceptance.

`POST /captures` accepts `operation_id`, `project_id`, `instance_key`,
`workspace:{path,base}`, `capture` and optional `recovery_policy:"resume_drained"`.
`workspace`, its `path` and its legacy `base` may be omitted; an omitted/empty
path defaults to the registered project directory. A supplied path must be an
existing absolute directory on the engine host.
An embedded participant supplies its explicit capture. A saved participant also
supplies exact `agent`, `source_uid` and `agent_revision`; KLM resolves its saved
instructions, settings and independent Library snapshot with source adoption
disabled. Caller-supplied capability snapshots are replaced by engine resolution.
Configuration gates are incompatible with these immutable preparations.

The returned standard receipt has a `result` containing the normalized capture,
saved source when applicable, instance key and normalized initial CWD with any
observed workspace provenance. It is
retained in the existing operation ledger and retrieved through the existing
operation endpoint. Retrying its original operation/body returns the original
preparation, even after source changes. No capture-handle table or scope service
is introduced. The application must retain the complete roster before starting it;
this endpoint alone does not implement atomic roster admission. Whole-instance
cancellation uses the group fence below.

Initial CWD is launch metadata, not a repository or filesystem access boundary.
Shared and overlapping paths are legal across preparations, instances and
integrations. Non-Git directories, the registered checkout, other/nested
repositories and arbitrary existing worktrees are legal. Directory scope comes
from the captured task instructions and normal tool policy; commands may change
directory or use another repository. Runner lifecycle code never creates,
resets, cleans or removes worktrees and does not inspect shell commands to enforce
directory scope.

Preparation collects read-only Git and directory observations on a best-effort
basis. `base` remains a caller-selected reference; when resolvable in the initial
CWD, `base_commit` records its observed commit separately from `initial_head`.
`project_root` observes the registered project's Git root;
`common_git_dir` and `worktree_git_dir` observe the initial CWD's repository.
Missing Git, unresolved bases and unavailable observations do not reject work.
These fields and directory identities are provenance only: admission, inputs,
turn scheduling and cold continuation check the actual launch directory and the
existing/nonremoved project policy, without comparing repository or directory
identities across turns. Unavailable launch directories fail explicitly; actual
native/process launch errors remain execution diagnostics.

Wire and receipt compatibility is unchanged. All legacy workspace fields and JSON
tags remain, including their non-omitted empty-string encoding: `path`, `base`,
`base_commit`, `initial_head`, `project_root`, `common_git_dir`,
`worktree_git_dir`, `directory_identity`, `common_git_identity` and
`worktree_git_identity`. Legacy preparation/create fields, field order and
marshalled digest encoding remain unchanged when optional purpose fields are absent.
Original receipts, captures, observed facts and native IDs remain immutable and
readable, including earlier linked-worktree preparations. An original receipt
retry returns its original result, not refreshed directory observations.

`POST /work` may supply `{operation_id,key,project_id,preparation_id,prompt}`.
`preparation_id` is the owning preparation's original operation ID, resolved only
within the authenticated integration/project. Both embedded leaders and saved
members use this path. Capture/source overrides are rejected. Admission uses the
retained engine-owned data without rereading mutable Agent/Library definitions.
The captured path is stored as `Session.ExecutionCWD` and propagated to native
sessions, model validation, owned shell jobs and mention preparation. Inputs,
scheduling and cold continuation use the stored session CWD. Integration/project/
instance binding, exact source resolution with `PreserveSource:true`, native
identity and all capture/manifest, receipt, cancellation and drainage safeguards
remain in force. Direct saved-Agent/coordinator admission defaults to the
registered project directory. Personal sessions, graph workspace contracts and
personal webhook/schedule policies retain their existing behavior.

`GET /work/{id}` and conversation reads additionally return
`native_context:{id}` for the current generation's retained native identity.
It is an identity observation, not proof of process liveness or settlement.

### Whole-instance cancellation fence

Groups are integration-scoped stable `instance_key` values, bound to one registered
project. Captures bind the key before any execution exists; reusing that key for a
different project conflicts. Other integrations cannot read or cancel its retained
participants. An unused key reads as an empty uncancelled group for the requested
project and may be cancelled before any preparation exists.

Cancellation stores an immutable internal seal in the existing operation ledger;
no group/scope service or new schema table is introduced. In the same transaction,
existing workers acquire `cancel_requested`, new claims are sealed and unclaimed
inputs are paused. Only then are their normal native/job cancellation paths
invoked. Preparation and work admission recheck the seal transactionally; input,
effect, shell admission, native permission reply, turn claim and recovery also
respect it. Original immutable receipts remain readable after cancellation, but
reading/retrying an old receipt does not authorize another execution.

The cancel operation's receipt `result` is the small sealed group identity with
`executions:[]`; it is not a drainage observation. Use GET for current retained
executions. Prepared-only cancellation therefore needs no native process. The
engine retries unfinished opted-in/group cancellation after restart and while
late admitted effects settle. `cancelling` or `interrupted` remains visible when
cessation/effects cannot be confirmed; a seal or native completion alone does not
manufacture `cancelled`. There is no unseal or cancelled-worker resume operation.

### Opt-in cold continuation

Prepared work and coordinators explicitly opted into `resume_drained` use this
policy. Personal sessions and older external executions without an explicit
[coordinator adoption](#interrupted-conversation-admission) retain their recovery
behavior. Complete-turn claims clear `processes_drained`; native runtime shutdown
records confirmed drainage separately from model completion. On startup, an
interrupted opted-in execution with reconciled drainage, its original native identity,
available initial CWD and settled jobs/application effects can become runnable in the
same execution/session/generation. One attributed `application_event` input keyed
by `recovery/<original turn ID>` contains recovery facts and unknown-inclusion
references. Original inputs, shell commands, native callbacks and MCP effects are
not replayed. The captured application role continues with engine-owned
`prompts/runner-recovery.md` guidance loaded through the existing internal prompt
loader; the admitted capture itself stays unchanged.

Opted-in native transports and shell jobs retain process-domain evidence before
execution. On Windows this is an unpredictable named kill-on-close Job plus the
original engine's process creation identity, with durable containment confirmation
before resuming the suspended target. Recovery first rejects a still-live original
engine, then inspects/drains that exact kernel Job; a root PID alone never supplies
kill authority or cessation proof. An unconfirmed pre-attachment start remains an
explicit admission uncertainty. Personal/legacy runtimes retain their unnamed Jobs.

Linux uses its existing subreaper/pidfd supervisor. The supervisor receives a
dedicated private receipt descriptor before target admission and fsyncs confirmed
domain drainage after engine-channel EOF or Close. Cold recovery requires that
receipt or a changed OS boot identity; disappearance of a supervisor/root PID is
not sufficient proof. Missing legacy ownership evidence remains explicit.

A reconciled interrupted shell job retains its original command, output bytes,
digest and workspace. Its state becomes `interrupted`, with an unknown exit
outcome and no manufactured exit code. It is physically settled, not classified as
successful. Recovery facts include the original job/result and unknown-inclusion
records. An unknown exit/effect outcome remains `owned_job_outcome_unknown`, even
after physical drainage; physical settlement alone does not authorize recovery.

Application effects already admitted must settle through their original reply.
Durable late replies and job completions signal targeted reevaluation after their
transactions. The existing two-second repair scan covers missed/coalesced wakes.
Both paths recheck current evidence and the same admission gates; a late reply
does not override an active job or another blocker. Recovery facts include the
actual retained reply and explicitly do not assert old native callback consumption.
Unadmitted calls retain their original identity, state and arguments as lost-callback
reference evidence; recovery never executes their application effect. MCP effects additionally retain engine-owned
`mcp_pending`/`mcp_replied`/`mcp_not_sent`/`mcp_unknown` records in the existing call
ledger. A lost arbitrary tool-call result is a specific `mcp_result_unknown`
blocker; resource discovery/read queries are distinguished from effectful calls.
External applications cannot manufacture MCP settlement through tool-reply APIs.

Lost native request/answer provenance remains retained. Recovery supplies request
references without replaying protected permission/elicitation answers. If the
harness establishes an actual new callback, it gets a fresh runner request ID even
when the native request ID is reused; its real offered schema and current callback
still require an explicit human reply. No old answer is rebound automatically.
Unanswered questions, permissions and elicitations block recovery, including
historical `unavailable`/`callback_lost` records without an answer. A retained
answer with an uncertain callback remains evidence only: recovery does not change
its request state to delivered. A genuinely re-established native callback in the
recovery turn receives a fresh request identity and needs its own human reply.

Specific `recovery_blocked` codes include `native_process_domain_missing`,
`native_process_domain_unconfirmed`, `owned_job_domain_missing`,
`owned_job_domain_unconfirmed`, `application_call_unsettled`,
`original_native_context_missing`, `workspace_unavailable`, `mcp_result_unknown`
and `recovery_context_exceeds_input_limit`. Typed native network timeouts receive
bounded-backoff automatic retries; other native failures retain their concrete
diagnostic rather than silently replacing the context. Cancelled executions never
enter this continuation path. Legacy generic interruptions become eligible only
from authoritative admission/timeout or late-reply ledger evidence, never by
matching an error string or sweeping unrelated native failures into retries.

### Interrupted-work admission

Require `extensions.interrupted_work_resume:true` before using the endpoint.
`POST /api/runner/work/{id}/resume` uses normal paired-client authentication and
integration ownership. All fields are required, bounded operation identity and
exact nonempty decimal-string revision/generation plus turn/session IDs:

```json
{
  "operation_id": "original-run/recovery-1/work-1",
  "expected_revision": "412",
  "expected_turn_id": "observed-interrupted-turn",
  "expected_session_id": "original-session",
  "expected_generation": "1"
}
```

The response is HTTP 202 with the existing immutable `runnerOperation` wrapper.
Its `result` contains `status` (`accepted`, `pending`, `blocked`), `work_id`,
`state`, `revision`, stable `reason`, safe `message`, and `execution` using the
existing execution DTO. An optional sibling `current` has the same result shape
and is a separate observation; it never rewrites the original receipt.

- **accepted** / `continuation_queued`: one reference-evidence continuation is
  durably queued for the original execution, session, generation, native context,
  capture and directory. It proves neither provider resumption nor objective success.
- **pending**: known in-flight application calls/jobs/native ownership must settle.
  `continuation_already_queued` means the existing retained input can be scheduled
  again after its launch prerequisite is restored; no second input or attempt was
  admitted.
- **blocked**: missing/unverified original context, unavailable directory, missing
  Git capture, unanswered human decisions, unknown job/MCP outcomes, cancellation,
  sealed group, incompatible capture or another concrete prerequisite.

An exact operation/body replay resolves before current state/revision checks and
returns its original result, even after execution advances. The target ID and all
request fields participate in the immutable digest. Changed operation bodies,
stale fences and non-interrupted/non-worker states return normal 409 runner errors;
missing fences return 400. Integration isolation uses the existing 403/404 errors.
Pending/blocked receipts stay pending/blocked: refresh work and use a **new**
operation for explicit reevaluation. Original receipts remain available through
`GET /operations/{operationId}`. No receipt grants additional user authorization.

Automatic and explicit admission share transactionally current settlement,
cancellation and group checks. Revision, turn, session, generation and active owner
are rechecked after native-context inspection; a stale preflight cannot overwrite
a newer execution. The existing unique `recovery/<interrupted turn ID>` input
identity prevents competing operations and automatic repair from creating two
continuations. Scheduling additionally pins native identity/reference and directory
to that admission; changing them cannot fall back to a new native context.

Native presence alone is insufficient. The engine reads native identity through
`sqliteSessionTx.native`, not ad-hoc JSON/table assumptions. Pi requires the exact
persisted JSONL header ID and absolute CWD; OpenCode reads the exact session row
and directory from its native database in read-only mode; Codex uses a bounded
read-only app-server `thread/read` with the captured thread ID and CWD. That probe
does not call `thread/start`, `thread/resume` or send a model input. Unavailable or
incompatible provider storage is conservatively blocked as
`original_native_context_missing`/`original_native_context_unverified` or
`original_context_identity_changed`. Probe drainage must also be confirmed.
The native adapters retain their existing exact-ID resume checks; a subsequent
provider refusal becomes a visible interruption with `provider_resume_failed`
attempt evidence, not replacement-session creation or an unbounded automatic retry.

Executions expose additive `interruption` diagnostics: original `cause`, safe
`summary`, `turn_id`, `occurred_at`, latest `observed_at`, current `status`, bounded
`blockers`, `next_action`, `latest_attempt`, and `settlement` counts/booleans.
Settlement distinguishes admitted/replied application calls, running/unknown jobs,
unknown MCP effects, unanswered human requests, retained answers, drainage and
context verification. `original_callback_consumption_confirmed` remains false.
The historical cause stays after blockers clear; later turn interruptions have
their own identity, with prior observations retained in execution events. These
diagnostics contain codes and counts, not raw arguments, results, native error
strings, credential paths or protected answers. Existing `error` remains compatible
and native history remains the source for detailed error evidence.

The recovery policy remains opt-in. This endpoint does not reopen cancelled work,
retry failed business objectives, recapture configuration, recreate a workspace,
execute a graph, replay an automation or resolve human decisions. Provider-native
continuation and business progression still require separate runtime validation.

Recorded cold provider proof under the former linked-worktree contract is
Windows/Codex 0.153.4: abrupt death of the owned
engine, named-domain reconciliation, original thread/session/capture/worktree and
included recovery input, with retained results and no repeated file edit. A focused
real-process Windows job check also retains pre-crash output without replay or a
fabricated exit code. Linux receipt-based recovery, other harness cold-resume
behavior, native request re-establishment and selected real-MCP variants remain
separate runtime acceptance paths; mechanism flags are not those acceptance claims.
That earlier evidence does not validate the relaxed initial-CWD behavior.

### Interrupted-conversation admission

Require `extensions.interrupted_conversation_resume:true` and use authenticated
`POST /api/runner/conversations/{id}/resume` for the owning integration's
`coordinator`. The worker endpoint remains worker-only. All fields below are
required; revision/generation are canonical positive decimal strings and owner,
turn and session identities are nonempty, at most 200 bytes each:

```json
{
  "operation_id": "original-conversation/recovery-1",
  "expected_execution_id": "original-coordinator-execution",
  "expected_project_id": "original-project",
  "expected_key": "original-conversation-key",
  "expected_revision": "412",
  "expected_turn_id": "observed-interrupted-turn",
  "expected_session_id": "original-session",
  "expected_generation": "12",
  "recovery_policy": "resume_drained"
}
```

Fresh admission requires `state:"interrupted"`, the exact URL/execution ID,
project/key and revision/turn/session/generation tuple. KLM rechecks ownership and
the tuple after original native-context inspection. The session's stored project
must also match. Stopped/cancelled states are ineligible; the exact interrupted
coordinator turn's durable `cancelling` execution event additionally blocks
recovery, even if Stop could not finish drainage and left it interrupted.

The [interrupted-work admission](#interrupted-work-admission) result shape,
immutable receipt ordering, native-context proof and settlement gates apply here.
For compatibility, `result.work_id` contains the coordinator execution ID. Exact
operation/body replay precedes current eligibility checks; coordinator requests
use a separate digest namespace. Active owners, cancellation/seals, unresolved
human requests, unknown jobs/MCP effects, unsettled application calls, unconfirmed
drainage, missing original Git capture or incompatible configuration still block.

An absent legacy recovery policy may be adopted only by this exact explicit
request. The policy commits atomically with successful continuation admission.
A blocked/pending attempt leaves an absent policy absent; it cannot silently
enable later automatic recovery. Existing `resume_drained` coordinators use the
same endpoint and gates. After opt-in, late original replies/job settlement use
the existing targeted wake and periodic reevaluation described under
[cold continuation](#opt-in-cold-continuation).

Admission retains the original execution, session, generation, native reference,
directory, Git capture and applied role/Library capture. The queued continuation
keeps the applied/desired equality check and bypasses `capture_request` refresh;
configuration cannot apply a replacement generation while a recovery boundary
exists or an opted-in owner is interrupted. Normal capture refresh resumes after
settlement clears that boundary.

The unique `recovery/<interrupted turn ID>` reference input is first in the bounded
retained-input claim, followed by other retained inputs in FIFO order. Only actual
[native inclusion evidence](#delivery-and-lifecycle-events) marks those inputs
included. Unknown old inputs keep their original identity and uncertainty;
retained replies do not confirm old callback consumption or authorize duplicate
effects. Recovery creates no human authorization, replacement work or business
assessment. The application processes genuinely included handoffs through its
ordinary result/assessment/publication tools.

## Delivery and lifecycle events

`steer` enters the next eligible native step; `queue` waits for turn completion.
`passive` can join an active turn but alone does not start an idle turn. A new
turn claims at most 32 inputs: the first actionable input, any admitted recovery
facts, and the oldest remaining inputs, ordered by their original ledger positions. An oversized passive backlog
may therefore straddle actionable inputs across turns; unselected inputs remain
retained, not included. Actionable inputs retain FIFO order. Source
kind/ID remain explicit even when native transport uses user-role messages.
Claim, native acceptance and observed inclusion remain separate; an ACK is not
inclusion. Mention snapshots use the existing contained, bounded preparation.
The same source kind/ID and body submitted under a new operation ID returns a
receipt for the canonical durable input, without redelivery or reopening completed
work. Original operation receipts remain immutable.

Pi/Codex native user-content inclusion reads both inline and streaming content,
including messages above 64 KiB. Marker matching uses bounded buffers with overlap;
only claimed inputs belonging to the exact execution and callback turn can become
included. Source read errors produce no partial inclusion writes. Repeated native
callbacks remain idempotent. Deployment does not scan native history, replay old
callbacks or convert historical unknown inputs into included records.

The December 10 Codemob forward check observed an 86,338-byte Pi native user message,
an exact matching `input_included` event and a successful read-only application call.
That establishes this large-content Pi path, not historical input repair, Codex
provider acceptance or an application-level report publication.

Coordinators with `configuration_gate=true` emit `capture_request` before a new
complete turn. This is a fixed lifecycle request, not a model tool. The owning
application replies through the same call-reply route with
`{capture,context?,error?}` after re-reading its definition. KLM validates the
capture and installs it at a drained generation boundary. This closes the queue /
external-file-edit boundary without making KLM interpret Factory files.
An [admitted recovery continuation](#interrupted-conversation-admission) instead
keeps its frozen capture and original generation.

Events include `execution`, `input`, `input_included`, `history_changed`, `job`,
`tool_call`, `effect_admitted`, `tool_reply`, `request`, `request_reply` and
`capture_request`. `history_changed` includes the actual `source_session_id` and
affected ordinals; readers retrieve real native messages/work rather than reports.

Owned tools are `shell_start`, `job_read`, `job_wait`, `job_cancel`. Command intent
precedes spawn. The same process continues after foreground release. Waits reserve
framing time within the 5,000 ms ceiling. Full output is retained separately from
its bounded preview. Stop/cancel drains the owned process domain; remote MCP
effects are not assumed undone. Selected MCP calls keep their existing synchronous
timeout/elicitation behavior and are not converted into jobs.

Human answer payloads are protected using the engine credential storage. Linux
therefore preserves the same database/key backup and explicit missing-key rules.
Question answers, permission decisions and elicitation actions are separate; none
becomes new human graph/session authorization. External grants cannot enter
personal project/global rule scopes.

## Session analysis purpose — December 1

`capture.purpose:"session_analysis"` is an optional, immutable tool profile.
Missing purpose retains ordinary runner behavior. Require the positive
`extensions.session_analysis`, `extensions.runner_evidence` and
`extensions.analysis_helpers` flags and the selected harness's
`mechanisms.session_analysis`. The mechanism is advertised only for a recorded
native restricted-tool probe on that platform/version. Managed installation
compatibility alone does not enable analysis.

Prepare through `POST /captures` with an explicit runtime, Library selection,
instructions, application tool manifest and instance key. KLM allocates an empty
owned `analysis-scratch` directory instead of using the caller's workspace.
Saved-Agent overrides, configuration gates and `resume_drained` are unavailable
for this purpose. Admit through `POST /work` using the resulting preparation ID.
The capture retains an empty project Git identity projection; it needs no command
credentials. Confirmed process/helper/effect settlement precedes owned scratch
cleanup. Uncertain drainage retains the scratch.

The analysis catalog omits runner jobs and native commands, arbitrary filesystem
read/write/edit, patching, native delegation and conversation/graph administration.
Pi uses the active-tool list and a pre-tool hook. OpenCode uses controlled native
tools/permissions and an unconditional pre-tool policy. Codex disables native
execution/image/browser/delegation features and rejects command/file/permission
approval callbacks. Dispatch and native permission handling retain the restriction
under YOLO. Questions and normal selected Library consultations/elicitation keep
their existing handling. This is a model tool restriction, not an OS sandbox or
a certification that selected external servers are read-only.

`selected_skill_read` reads only assets of frozen selected skills, through an owned
root and snapshot validation. Arguments are `{name,path?,offset?}`; `SKILL.md` is
the default. Replies contain at most 32 KiB, base64 `data`, a text representation
when valid UTF-8, revision, offsets and EOF. It grants no command execution.

The primary analyzer has the existing engine-owned `subagent_run` replacement and
`subagent_output_read`. One optional batch accepts 1–8 fresh leaf children, with
at most four executing. Runtime/model/effort and selected skill snapshots are
frozen from the parent; helper MCP selections are empty. Saved specialists,
runtime overrides, inherit-all, reuse and recursion are rejected. The native
wrapper blocks until every admitted child settles, and application/Library
dispatch also prevents the parent continuing while the batch is active. Stop
cancels and joins running and queued children. Helpers keep actual native history
and durable invocation/batch relationships; their records include
`analysis_execution_id`, which the application maps to its analysis identity.

Helper application calls retain the parent's `execution_id`/`turn_id` and add
`source_session_id` plus `analysis_helper:true`. Admit validates the actual live
child and its persisted invocation. Native call IDs are namespaced internally per
child, while the payload preserves the native ID. Helpers cannot publish with
`primary_report:true`. The application must preserve the helper metadata and
enforce its own artifact/report ownership. Helper questions appear in the parent
work's retained requests and reply through its existing exact request endpoint.

Both `/tool-calls/{callId}/admit` and `/reply` accept optional
`source_session_id` / `analysis_helper` fields and reject mismatches against the
persisted call. Omitted fields retain older callers' receipt digests. Reply records
may settle an already-admitted effect after cancellation; they do not authorize a
new effect. The focused helper fixture covers the application's actual metadata
payload and rejection of another child's identity.

Additional routes under `/api/runner/work/{workId}`:

| Route | Contract |
| --- | --- |
| `GET /evidence/sources?after=…` | Up to 128 source records, `coverage`, `next_after`, `has_more`. Continue with the opaque `next_after` until exhausted. Enumerates every retained generation, proven engine/native descendants and retained job output. |
| `GET /evidence/events?source_id=…&through=…&after=…&limit=…&query=…&type=…` | Frozen source ID and upper ordinal are required. Returns all retained event types, digest-bound references, bounded data/snippets and opaque `next_after`/`has_more`. Search has a 128-row/2 MiB scan budget; an empty match page can still require continuation inside a large event. |
| `GET /evidence/content?source_id=…&ordinal=…&digest=…&offset=…` | Existing base64 `data`, offsets, total bytes, digest and `hasMore` envelope; ownership and frozen revision/digest are checked. Job output uses the same envelope with raw command bytes. |
| `GET /helpers` | Durable helper identity, title, invocation state/activity, outcome error and parent/batch identity. |
| `GET /history` and `GET /content` with `source_session_id` | Existing native envelopes for an owned generation or a proven analysis helper; unrelated sessions are rejected. |

Treat `source_id`, source-pagination `next_after` and event-search `next_after` as
opaque strings. `session_id` is separate native-history routing metadata and must
not replace a frozen evidence source ID. Sources pin the observed database
revision; events changed after that cut return `unavailable` metadata instead of
new bytes. Content uses the exact citation digest. Finalized job evidence pins its
retained output digest and verifies owned file bytes before exposure, with a
bounded integrity deadline. Missing original job-generation/time provenance and
unrecorded native children/transcripts remain explicit coverage gaps.

Focused Windows amd64 native evidence: Pi 0.85.1 active parent/helper catalogs and
direct pre-tool denials; OpenCode 1.18.35 actual local fixture model catalogs,
selected external parent tools, empty helper MCPs and direct preflight denials;
Codex 0.153.4 local fixture model catalogs with only gateway/resource/question
tools and the primary-only dynamic helper tool. No real inference or upstream
provider/MCP operation is involved. Reproduce with
`node probes/session-analysis-pi.mjs <installed-pi-package>` and
`KLM_RUN_ANALYSIS_NATIVE_PROBES=1 go test -run '^TestRunnerAnalysisNative(Codex|OpenCode)Surface$' -count=1 -v .`.
Source fixtures are in [runner_analysis_test.go](runner_analysis_test.go).

Linux amd64 Pi 1.5.2 and Codex 0.169.0 passed the corresponding restricted-profile
probes on VPS-KLM on December 1 and now advertise analysis support. The isolated
Pi probe checked exact parent/helper active catalogs and direct pre-tool denial.
The Codex probe used exported production controls and a loopback model fixture to
check gateway/resource/question-only catalogs, the primary-only helper tool and
unselected MCP exclusion. No real provider inference or production MCP call ran.
The platform/version gate test passed on Windows and Linux. OpenCode Linux remains
unvalidated for this purpose and is not enabled implicitly. Werbert/KLM were then
published together; live user analysis, selected upstream consultations and full
Agent/Team acceptance remain separate from these probe results.

## Recorded checks and acceptance boundary

November 18 initial-CWD compatibility: the Windows dev build passed with
`go build -tags dev -o C:\Users\Samuel\AppData\Local\Temp\opencode\klm-initial-cwd-dev.exe .`
from `engine/`, after verifying the output parent. No runner was launched or
restarted. Shared/non-Git/other-or-nested-repository paths, old receipt retries,
unavailable launch directories and same-context continuation under relaxed
semantics remain runtime validation work. No platform-specific source changed,
so no Linux cross-build was run for this slice.

Targeted SQLite/HTTP checks cover origin immutability, operation-body conflicts,
unique Assignment keys, ordinary exact-ID/inventory/subscription exclusion and
retained native history. Real isolated pinned Pi 0.85.1, OpenCode 1.18.35 and Codex
0.153.4 runner checks reached operational calls, exact unanswered native questions,
original worker receipt recovery, Foreman-only Stop and independent work cancel.
Original auth and saved-Agent bytes remained unchanged; owned jobs/processes were
drained. No human answer was fabricated.

Native integrated checks use `KLM_RUN_FACTORY_NATIVE_PROBE=1` and
`KLM_FACTORY_PROBE_HARNESS=pi|opencode|codex` with the focused
`TestRunnerNativeCodexOwnedBoundary` test (historical test name). These are
explicit real-provider opt-ins, not part of normal validation.

The representative authenticated local-discovery/pairing and Pi browser journey
now includes actual human answer delivery/resumption, retained output and separate
objective assessment; see `../FACTORY_BROWSER_VALIDATION.md` and
`../FACTORY_IMPLEMENTATION_COMPLETION.md` for source cohorts and driver limits.
Installed-engine rollout, selected upstream MCP variants, restart permutations,
native compaction and Linux runtime acceptance remain human checks. Full suites,
installers and deployment were not performed for this delivery.
