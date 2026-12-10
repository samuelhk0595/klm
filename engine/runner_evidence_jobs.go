package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (a *app) openRunnerEvidenceJob(ctx context.Context, execution runnerExecution, source string) (*os.File, runnerJob, error) {
	var job runnerJob
	id, digest, ok := strings.Cut(strings.TrimPrefix(source, "job:"), "@")
	if !ok || !delegationDigest(digest) || !filepath.IsLocal(id) || strings.ContainsAny(id, "/\\") {
		return nil, job, controlError(409, "Full job evidence is unavailable or has an invalid frozen identity.")
	}
	var raw []byte
	if err := a.store.readers.QueryRowContext(ctx, `SELECT body FROM runner_jobs WHERE execution_id=? AND id=?`, execution.ID, id).Scan(&raw); err != nil {
		return nil, job, err
	}
	if err := json.Unmarshal(raw, &job); err != nil {
		return nil, job, err
	}
	if job.Digest != digest {
		return nil, job, errSQLiteContentChanged
	}
	root, err := os.OpenRoot(filepath.Join(a.dir, "runner-output"))
	if err != nil {
		return nil, job, err
	}
	defer root.Close()
	file, err := root.Open(id + ".log")
	if err != nil {
		return nil, job, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != job.Bytes {
		file.Close()
		return nil, job, errors.New("Retained job output is missing or its size changed.")
	}
	// Retained output is immutable through the API. Verify bytes before exposing
	// them, with a bounded integrity deadline independent of the search budget.
	verifyCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	hash := sha256.New()
	buffer := make([]byte, 64<<10)
	for {
		if err := verifyCtx.Err(); err != nil {
			file.Close()
			return nil, job, err
		}
		n, err := file.Read(buffer)
		if n > 0 {
			_, _ = hash.Write(buffer[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			file.Close()
			return nil, job, err
		}
	}
	if hex.EncodeToString(hash.Sum(nil)) != digest {
		file.Close()
		return nil, job, errors.New("Retained job output digest does not match its frozen evidence.")
	}
	return file, job, nil
}

func (a *app) runnerJobEvidenceHTTP(w http.ResponseWriter, r *http.Request, execution runnerExecution, content bool) {
	source := r.URL.Query().Get("source_id")
	file, job, err := a.openRunnerEvidenceJob(r.Context(), execution, source)
	if err != nil {
		runnerEvidenceHTTPError(w, err)
		return
	}
	defer file.Close()
	if content {
		if r.URL.Query().Get("digest") != job.Digest || r.URL.Query().Get("ordinal") != "0" {
			fail(w, 409, "Job content identity changed.")
			return
		}
		offset := int64(0)
		if value := r.URL.Query().Get("offset"); value != "" {
			offset, err = strconv.ParseInt(value, 10, 64)
		}
		if err != nil || offset < 0 || offset > job.Bytes {
			fail(w, 400, "Invalid job content offset.")
			return
		}
		chunk := make([]byte, min(int64(sqliteContentChunkBytes), job.Bytes-offset))
		n, err := file.ReadAt(chunk, offset)
		if err != nil && err != io.EOF {
			sqlHTTPError(w, err)
			return
		}
		respond(w, 200, sqliteContentPage{Data: chunk[:n], Offset: offset, NextOffset: offset + int64(n), TotalBytes: job.Bytes, Digest: job.Digest, HasMore: offset+int64(n) < job.Bytes})
		return
	}
	if r.URL.Query().Get("through") != "0" {
		fail(w, 400, "Use the frozen job output upper ordinal.")
		return
	}
	page := runnerEvidencePage{Events: []runnerEvidenceEvent{}, NextAfter: "0"}
	if r.URL.Query().Get("after") == "0" {
		respond(w, 200, page)
		return
	}
	query := strings.ToLower(r.URL.Query().Get("query"))
	if len(query) > 1024 {
		fail(w, 400, "Evidence query exceeds 1024 bytes.")
		return
	}
	offset := int64(0)
	if cursor := r.URL.Query().Get("after"); cursor != "" {
		offset, err = strconv.ParseInt(strings.TrimPrefix(cursor, "scan:"), 10, 64)
		if err != nil || offset < 0 || offset > job.Bytes {
			fail(w, 400, "Invalid job scan cursor.")
			return
		}
	}
	matched := query == ""
	snippet := ""
	budget := int64(2 << 20)
	for !matched && offset < job.Bytes && budget > 0 {
		start := max(int64(0), offset-int64(len(query)))
		chunk := make([]byte, min(int64(sqliteContentChunkBytes), job.Bytes-start, budget))
		n, err := file.ReadAt(chunk, start)
		if err != nil && err != io.EOF {
			sqlHTTPError(w, err)
			return
		}
		budget -= int64(n)
		offset = start + int64(n)
		if index := strings.Index(strings.ToLower(string(chunk[:n])), query); index >= 0 {
			matched = true
			snippet = delegationExcerpt(string(chunk[max(0, index-100):min(n, index+len(query)+200)]), 512)
		}
		if n == 0 {
			break
		}
	}
	if matched && (r.URL.Query().Get("type") == "" || r.URL.Query().Get("type") == "job_output") {
		page.Events = append(page.Events, runnerEvidenceEvent{SourceID: source, Ordinal: "0", EventID: job.ID, Type: "job_output", Digest: job.Digest, TextPreview: snippet, Content: &sqliteEventContent{Key: source, Digest: job.Digest, Bytes: job.Bytes}})
	} else if !matched && offset < job.Bytes {
		page.NextAfter = "scan:" + strconv.FormatInt(offset, 10)
		page.HasMore = true
	}
	respond(w, 200, page)
}
