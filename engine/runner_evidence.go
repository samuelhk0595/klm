package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type runnerEvidenceSource struct {
	SourceID       string   `json:"source_id"`
	SessionID      string   `json:"session_id"`
	Generation     string   `json:"generation"`
	ParentSourceID string   `json:"parent_source_id,omitempty"`
	Kind           string   `json:"kind"`
	UpperOrdinal   string   `json:"upper_ordinal"`
	Revision       string   `json:"revision"`
	Coverage       []string `json:"coverage"`
}

func runnerEvidenceHTTPError(w http.ResponseWriter, err error) {
	if errors.Is(err, errSQLiteContentChanged) {
		fail(w, 409, err.Error())
		return
	}
	sqlHTTPError(w, err)
}

func sqliteDecimalGreater(left, right string) bool {
	return len(left) > len(right) || len(left) == len(right) && left > right
}

// Both root generations and descendant ownership come from durable engine
// identities. No event text or caller-supplied parent claim participates.
const runnerEvidenceTree = `WITH RECURSIVE owned(session_id,generation,parent,kind) AS (
 SELECT session_id,generation,'','generation' FROM runner_generations WHERE execution_id=?
 UNION
 SELECT s.id,o.generation,o.session_id,CASE WHEN d.id IS NOT NULL THEN 'engine_subagent' ELSE 'native_subagent' END
 FROM owned o JOIN data_sessions s ON s.parent_id=o.session_id AND s.role='subagent'
 LEFT JOIN data_delegation_children d ON d.id=s.id AND d.x_parentSessionId=o.session_id
) `

type runnerEvidenceSourcesPage struct {
	Sources   []runnerEvidenceSource `json:"sources"`
	Coverage  []string               `json:"coverage"`
	NextAfter string                 `json:"next_after"`
	HasMore   bool                   `json:"has_more"`
}

func runnerEvidenceSources(ctx context.Context, q sqliteQuery, executionID, after string) (runnerEvidenceSourcesPage, error) {
	page := runnerEvidenceSourcesPage{Sources: []runnerEvidenceSource{}, Coverage: []string{"Native children without a retained engine identity and parent relationship cannot be enumerated; unrecorded native transcript coverage is unknown."}}
	var cutoff string
	if err := q.QueryRowContext(ctx, `SELECT value FROM store_meta WHERE key='revision'`).Scan(&cutoff); err != nil {
		return page, err
	}
	if after != "" {
		var ok bool
		after, cutoff, ok = strings.Cut(after, "@")
		if !ok || !delegationRevision(cutoff) {
			return page, controlError(400, "Invalid evidence source continuation.")
		}
	}
	rows, err := q.QueryContext(ctx, runnerEvidenceTree+`, source_rows AS (
 SELECT 'session:'||o.session_id source_key,o.session_id,o.generation,o.parent,o.kind,coalesce(c.size,0)-1 upper_ordinal,'' digest
 FROM owned o LEFT JOIN record_collections c ON c.parent_table='sessions' AND c.parent_id=o.session_id AND c.field='events'
 UNION ALL
 SELECT 'job:'||j.id,coalesce(json_extract(j.body,'$.source_session_id'),''),coalesce(g.generation,''),coalesce(json_extract(j.body,'$.source_session_id'),''),'job_output',CASE WHEN coalesce(json_extract(j.body,'$.digest'),'')='' THEN -1 ELSE 0 END,coalesce(json_extract(j.body,'$.digest'),'')
 FROM runner_jobs j LEFT JOIN runner_generations g ON g.execution_id=j.execution_id AND g.session_id=json_extract(j.body,'$.source_session_id') WHERE j.execution_id=?
) SELECT source_key,session_id,generation,parent,kind,upper_ordinal,digest FROM source_rows WHERE source_key>? ORDER BY source_key LIMIT 129`, executionID, executionID, after)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Sources) == 128 {
			page.HasMore = true
			break
		}
		var source runnerEvidenceSource
		var key, digest string
		var upper int64
		if err := rows.Scan(&key, &source.SessionID, &source.Generation, &source.ParentSourceID, &source.Kind, &upper, &digest); err != nil {
			return page, err
		}
		source.SourceID = source.SessionID + "@" + cutoff
		source.Revision = cutoff
		if source.ParentSourceID != "" {
			source.ParentSourceID += "@" + cutoff
		}
		source.UpperOrdinal = strconv.FormatInt(upper, 10)
		source.Coverage = []string{}
		if source.Kind == "native_subagent" {
			source.Coverage = append(source.Coverage, "Only engine-retained native child events are available; native transcript completeness is unknown.")
		}
		if source.Kind == "job_output" {
			source.SourceID = key + "@" + digest
			if digest == "" {
				source.SourceID = key + "@unavailable"
				source.Coverage = append(source.Coverage, "Full job output is not finalized; retained previews remain in native history.")
			}
			if source.SessionID == "" {
				source.Coverage = append(source.Coverage, "The original job's native generation was not recorded.")
			}
			source.Coverage = append(source.Coverage, "Output has no independent recorded timestamp; use its parent command/job notices for time context.")
		}
		page.Sources = append(page.Sources, source)
		page.NextAfter = key + "@" + cutoff
	}
	return page, rows.Err()
}

func runnerEvidenceOwned(ctx context.Context, q sqliteQuery, executionID, sourceID string) error {
	var found bool
	err := q.QueryRowContext(ctx, runnerEvidenceTree+`SELECT EXISTS(SELECT 1 FROM owned WHERE session_id=?)`, executionID, sourceID).Scan(&found)
	if err != nil {
		return err
	}
	if !found {
		return sql.ErrNoRows
	}
	return nil
}

func (a *app) runnerEvidenceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/runner/work/{runnerId}/evidence/sources", a.runnerEvidenceSourcesHTTP)
	mux.HandleFunc("GET /api/runner/work/{runnerId}/evidence/events", a.runnerEvidenceEventsHTTP)
	mux.HandleFunc("GET /api/runner/work/{runnerId}/evidence/content", a.runnerEvidenceContentHTTP)
	mux.HandleFunc("GET /api/runner/work/{runnerId}/helpers", a.runnerHelpersHTTP)
}

func (a *app) runnerEvidenceSourcesHTTP(w http.ResponseWriter, r *http.Request) {
	execution, err := a.runnerOwned(r)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	var page runnerEvidenceSourcesPage
	err = a.store.readSnapshot(r.Context(), func(tx *sql.Tx) error {
		var e error
		page, e = runnerEvidenceSources(r.Context(), tx, execution.ID, r.URL.Query().Get("after"))
		return e
	})
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	respond(w, 200, page)
}

type runnerEvidenceEvent struct {
	SourceID    string              `json:"source_id"`
	Ordinal     string              `json:"ordinal"`
	EventID     string              `json:"event_id"`
	Type        string              `json:"type"`
	At          string              `json:"at"`
	Digest      string              `json:"digest"`
	Data        json.RawMessage     `json:"data,omitempty"`
	TextPreview string              `json:"text_preview,omitempty"`
	Content     *sqliteEventContent `json:"content,omitempty"`
	Unavailable string              `json:"unavailable,omitempty"`
}

func runnerEvidenceSourceIdentity(source string) (string, string, error) {
	session, cutoff, ok := strings.Cut(source, "@")
	if !ok || session == "" || !delegationRevision(cutoff) {
		return "", "", controlError(400, "Use the frozen opaque source_id returned by evidence/sources.")
	}
	return session, cutoff, nil
}

type runnerEvidencePage struct {
	Events    []runnerEvidenceEvent `json:"events"`
	NextAfter string                `json:"next_after"`
	HasMore   bool                  `json:"has_more"`
}

// after is an opaque continuation. An intra-event cursor pins the digest so a
// long body cannot change between bounded search scans without an explicit error.
func readRunnerEvidenceEvents(ctx context.Context, q sqliteQuery, sessionID string, values map[string]string) (runnerEvidencePage, error) {
	page := runnerEvidencePage{Events: []runnerEvidenceEvent{}, NextAfter: values["after"]}
	through, err := strconv.ParseInt(values["through"], 10, 64)
	if err != nil || through < -1 {
		return page, controlError(400, "A frozen through upper ordinal is required.")
	}
	after := int64(-1)
	offset := int64(0)
	pinned := ""
	if values["after"] != "" {
		parts := strings.Split(values["after"], ":")
		after, err = strconv.ParseInt(parts[0], 10, 64)
		if err != nil || after < -1 {
			return page, controlError(400, "Invalid evidence cursor.")
		}
		if len(parts) == 3 {
			offset, err = strconv.ParseInt(parts[1], 10, 64)
			pinned = parts[2]
			if err != nil || offset < 0 || !delegationDigest(pinned) {
				return page, controlError(400, "Invalid evidence scan cursor.")
			}
			after--
		} else if len(parts) != 1 {
			return page, controlError(400, "Invalid evidence cursor.")
		}
	}
	limit := 25
	if values["limit"] != "" {
		limit, err = strconv.Atoi(values["limit"])
		if err != nil || limit < 1 || limit > 50 {
			return page, controlError(400, "Evidence limit must be 1 to 50.")
		}
	}
	if len(values["query"]) > 1024 {
		return page, controlError(400, "Evidence query exceeds 1024 bytes.")
	}
	needle, _ := json.Marshal(strings.ToLower(values["query"]))
	needle = needle[1 : len(needle)-1]
	rows, err := q.QueryContext(ctx, `SELECT id,record_id,position,kind,created_at,digest,payload_bytes,revision FROM data_session_events WHERE owner_id=? AND position>? AND position<=? ORDER BY position LIMIT 128`, sessionID, after, through)
	if err != nil {
		return page, err
	}
	type meta struct {
		key, id, kind, at, digest, revision string
		position, size                      int64
	}
	metadata := []meta{}
	for rows.Next() {
		var m meta
		if err := rows.Scan(&m.key, &m.id, &m.position, &m.kind, &m.at, &m.digest, &m.size, &m.revision); err != nil {
			rows.Close()
			return page, err
		}
		metadata = append(metadata, m)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return page, err
	}
	if pinned != "" && (len(metadata) == 0 || metadata[0].position != after+1) {
		return page, errSQLiteContentChanged
	}
	budget := int64(2 << 20)
	for _, m := range metadata {
		if pinned != "" && m.digest != pinned {
			return page, errSQLiteContentChanged
		}
		entry := runnerEvidenceEvent{SourceID: sessionID, Ordinal: strconv.FormatInt(m.position, 10), EventID: m.id, Type: m.kind, At: m.at, Digest: m.digest, Content: &sqliteEventContent{Key: m.key, Digest: m.digest, Bytes: m.size}}
		if cutoff := values["source_revision"]; cutoff != "" {
			entry.SourceID = sessionID + "@" + cutoff
			if sqliteDecimalGreater(m.revision, cutoff) {
				entry.Content = nil
				entry.Digest = ""
				entry.Unavailable = "Retained event changed after this evidence cutoff; its frozen content is unavailable."
				page.Events = append(page.Events, entry)
				page.NextAfter = entry.Ordinal
				offset = 0
				pinned = ""
				if len(page.Events) >= limit {
					break
				}
				continue
			}
		}
		matched := values["query"] == ""
		if values["type"] != "" && values["type"] != m.kind {
			page.NextAfter = entry.Ordinal
			offset = 0
			pinned = ""
			continue
		}
		if !matched {
			// Overlap the preceding chunk, including after a page boundary.
			start := max(int64(0), offset-int64(utf8.UTFMax*len(needle)))
			for start < m.size && budget > 0 {
				chunk, err := readSQLiteContent(ctx, q, "session_events", m.key, m.digest, start, int(min(int64(sqliteContentChunkBytes), budget)))
				if err != nil {
					return page, err
				}
				budget -= int64(len(chunk.Data))
				if snippet, found := runnerEvidenceSearchPreview(chunk.Data, string(needle)); found {
					matched = true
					entry.TextPreview = snippet
					break
				}
				offset = chunk.NextOffset
				if !chunk.HasMore {
					break
				}
				start = max(start+1, chunk.NextOffset-int64(utf8.UTFMax*len(needle)))
			}
			if !matched && offset < m.size && budget <= 0 {
				page.NextAfter = entry.Ordinal + ":" + strconv.FormatInt(offset, 10) + ":" + m.digest
				page.HasMore = true
				return page, nil
			}
		}
		if matched {
			if m.size <= 32<<10 {
				body, err := readSQLiteContent(ctx, q, "session_events", m.key, m.digest, 0, sqliteContentChunkBytes)
				if err != nil {
					return page, err
				}
				entry.Data = json.RawMessage(body.Data)
			}
			page.Events = append(page.Events, entry)
		}
		page.NextAfter = entry.Ordinal
		offset = 0
		pinned = ""
		if len(page.Events) >= limit || budget <= 0 {
			break
		}
	}
	last := after
	if page.NextAfter != "" {
		last, _ = strconv.ParseInt(page.NextAfter, 10, 64)
	}
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM data_session_events WHERE owner_id=? AND position>? AND position<=?)`, sessionID, last, through).Scan(&page.HasMore)
	return page, err
}

// Lowercasing can change UTF-8 byte widths. Translate the match back to original
// byte offsets before slicing, retaining the evidence's original spelling.
func runnerEvidenceSearchPreview(data []byte, needle string) (string, bool) {
	text := string(data)
	index := strings.Index(strings.ToLower(text), needle)
	if index < 0 {
		return "", false
	}
	start, end, lowered := 0, len(data), 0
	for offset, r := range text {
		width := utf8.RuneLen(unicode.ToLower(r))
		if lowered <= index && index < lowered+width {
			start = offset
		}
		lowered += width
		if lowered >= index+len(needle) {
			_, size := utf8.DecodeRuneInString(text[offset:])
			end = offset + size
			break
		}
	}
	start, end = max(0, start-100), min(len(data), end+200)
	for start < end && !utf8.RuneStart(data[start]) {
		start++
	}
	for end < len(data) && end > start && !utf8.RuneStart(data[end]) {
		end--
	}
	return delegationExcerpt(strings.ToValidUTF8(text[start:end], "\uFFFD"), 512), true
}

func (a *app) runnerEvidenceEventsHTTP(w http.ResponseWriter, r *http.Request) {
	execution, err := a.runnerOwned(r)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	values := map[string]string{}
	for _, key := range []string{"through", "after", "limit", "query", "type"} {
		values[key] = r.URL.Query().Get(key)
	}
	source := r.URL.Query().Get("source_id")
	if strings.HasPrefix(source, "job:") {
		a.runnerJobEvidenceHTTP(w, r, execution, false)
		return
	}
	session, cutoff, err := runnerEvidenceSourceIdentity(source)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	values["source_revision"] = cutoff
	var page runnerEvidencePage
	err = a.store.readSnapshot(r.Context(), func(tx *sql.Tx) error {
		if err := runnerEvidenceOwned(r.Context(), tx, execution.ID, session); err != nil {
			return err
		}
		var e error
		page, e = readRunnerEvidenceEvents(r.Context(), tx, session, values)
		return e
	})
	if err != nil {
		runnerEvidenceHTTPError(w, err)
		return
	}
	respond(w, 200, page)
}

func (a *app) runnerEvidenceContentHTTP(w http.ResponseWriter, r *http.Request) {
	execution, err := a.runnerOwned(r)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	source := r.URL.Query().Get("source_id")
	if strings.HasPrefix(source, "job:") {
		a.runnerJobEvidenceHTTP(w, r, execution, true)
		return
	}
	session, cutoff, err := runnerEvidenceSourceIdentity(source)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	ordinal, err := strconv.ParseInt(r.URL.Query().Get("ordinal"), 10, 64)
	if err != nil || ordinal < 0 {
		fail(w, 400, "Invalid event ordinal.")
		return
	}
	offset := int64(0)
	if value := r.URL.Query().Get("offset"); value != "" {
		offset, err = strconv.ParseInt(value, 10, 64)
	}
	if err != nil || offset < 0 {
		fail(w, 400, "Invalid content offset.")
		return
	}
	var page sqliteContentPage
	err = a.store.readSnapshot(r.Context(), func(tx *sql.Tx) error {
		if err := runnerEvidenceOwned(r.Context(), tx, execution.ID, session); err != nil {
			return err
		}
		key := sqliteOwnedKey(session, strconv.FormatInt(ordinal, 10))
		var changed string
		if err := tx.QueryRowContext(r.Context(), `SELECT revision FROM data_session_events WHERE id=?`, key).Scan(&changed); err != nil {
			return err
		}
		if sqliteDecimalGreater(changed, cutoff) {
			return controlError(409, "Frozen event content is unavailable after mutation.")
		}
		var err error
		page, err = readSQLiteContent(r.Context(), tx, "session_events", key, r.URL.Query().Get("digest"), offset, sqliteContentChunkBytes)
		return err
	})
	if err != nil {
		runnerEvidenceHTTPError(w, err)
		return
	}
	respond(w, 200, page)
}

func (a *app) runnerHelpersHTTP(w http.ResponseWriter, r *http.Request) {
	execution, err := a.runnerOwned(r)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	helpers := []map[string]any{}
	err = a.store.readSnapshot(r.Context(), func(tx *sql.Tx) error {
		ids, err := sqliteQueryIDs(r.Context(), tx, `SELECT i.id FROM data_delegation_invocations i JOIN runner_generations g ON g.session_id=i.x_parentSessionId WHERE g.execution_id=? ORDER BY i.created_at,i.id LIMIT 65`, execution.ID)
		if err != nil {
			return err
		}
		if len(ids) > 64 {
			return controlError(409, "Helper history exceeds the bounded source list.")
		}
		st := &sqliteSessionTx{ctx: r.Context(), tx: tx}
		for _, id := range ids {
			item, err := st.delegationInvocation(id)
			if err != nil {
				return err
			}
			session, err := st.sessionMeta(item.ChildSessionID)
			if err != nil {
				return err
			}
			activity := string(item.State)
			if item.State == DelegationInvocationTerminal {
				activity = string(item.Outcome)
			}
			helpers = append(helpers, map[string]any{"id": item.ID, "session_id": session.ID, "title": session.Title, "state": item.State, "activity": activity, "error": item.Error, "batch_id": item.BatchID, "parent_session_id": item.ParentSessionID})
		}
		return nil
	})
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	respond(w, 200, map[string]any{"helpers": helpers})
}
