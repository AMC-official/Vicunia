package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"
)

// --- Background Hugging Face download jobs (HTTP API) ---
//
// The TUI runs one download at a time on its own screen. The API gives every
// request an id, so a client can poll progress and cancel. Both paths call
// the same hfFetchAndImport function; there is no second downloader.

type hfJob struct {
	mu sync.Mutex

	ID       string
	Repo     string
	File     string
	Dest     string
	ToOllama bool
	Status   string
	Err      string
	Done     int64
	Total    int64
	Finished bool
	Path     string
	Model    string
	Deleted  bool
	Started  time.Time
	cancel   context.CancelFunc
}

func (j *hfJob) setProgress(done, total int64) {
	j.mu.Lock()
	j.Done = done
	if total > 0 {
		j.Total = total
	}
	j.mu.Unlock()
}

func (j *hfJob) setStatus(s string) {
	j.mu.Lock()
	j.Status = s
	j.mu.Unlock()
}

func (j *hfJob) finish(res hfImportResult, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err != nil {
		if errors.Is(err, context.Canceled) {
			// Cancellation is a terminal user action, not a failed download.
			j.Err = ""
			j.Status = "cancelled"
		} else {
			j.Err = err.Error()
			j.Status = "error"
		}
	} else {
		j.Path = res.Download.Path
		j.Model = res.Model
		j.Deleted = res.SourceDeleted
		if res.Model != "" {
			j.Status = "imported"
		} else {
			j.Status = "done"
		}
	}
	j.Finished = true
	if j.cancel != nil {
		j.cancel()
	}
}

// payload is the JSON view of a job. The token is never included.
func (j *hfJob) payload() map[string]interface{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	pct := 0.0
	if j.Total > 0 {
		pct = float64(j.Done) / float64(j.Total) * 100
	}
	return map[string]interface{}{
		"id":             j.ID,
		"repo":           j.Repo,
		"file":           j.File,
		"dest":           j.Dest,
		"to_ollama":      j.ToOllama,
		"status":         j.Status,
		"error":          j.Err,
		"done":           j.Done,
		"total":          j.Total,
		"percent":        pct,
		"finished":       j.Finished,
		"path":           j.Path,
		"model":          j.Model,
		"source_deleted": j.Deleted,
		"started_unix":   j.Started.Unix(),
	}
}

func (j *hfJob) active() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return !j.Finished
}

type hfJobStore struct {
	mu   sync.Mutex
	seq  int
	jobs map[string]*hfJob
}

func newHFJobStore() *hfJobStore {
	return &hfJobStore{jobs: make(map[string]*hfJob)}
}

// start launches one download+import job. dest must be an absolute folder.
func (s *hfJobStore) start(cfg Config, host, repo string, f hfFile, dest, token string, toOllama bool) (*hfJob, error) {
	if !filepath.IsAbs(dest) {
		return nil, fmt.Errorf("dest must be an absolute path")
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &hfJob{
		Repo: repo, File: f.Path, Dest: dest, ToOllama: toOllama,
		Status: "downloading", Started: time.Now(), cancel: cancel,
	}
	s.mu.Lock()
	s.seq++
	j.ID = fmt.Sprintf("hf-%d", s.seq)
	s.jobs[j.ID] = j
	s.pruneLocked()
	s.mu.Unlock()

	go func() {
		res, err := hfFetchAndImport(ctx, cfg, host, repo, f, dest, token, toOllama,
			func(done, total int64) { j.setProgress(done, total) },
			func(st string) { j.setStatus(st) })
		j.finish(res, err)
	}()
	return j, nil
}

// pruneLocked drops old finished jobs so the map cannot grow forever.
func (s *hfJobStore) pruneLocked() {
	if len(s.jobs) <= 100 {
		return
	}
	var oldest *hfJob
	for _, j := range s.jobs {
		if !j.active() && (oldest == nil || j.Started.Before(oldest.Started)) {
			oldest = j
		}
	}
	if oldest != nil {
		delete(s.jobs, oldest.ID)
	}
}

func (s *hfJobStore) get(id string) *hfJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[id]
}

func (s *hfJobStore) list() []*hfJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*hfJob, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, j)
	}
	return out
}

func (s *hfJobStore) activeCount() int {
	n := 0
	for _, j := range s.list() {
		if j.active() {
			n++
		}
	}
	return n
}

func (s *hfJobStore) cancel(id string) bool {
	j := s.get(id)
	if j == nil {
		return false
	}
	// Keep the finished check, cancellation and status update under one lock.
	// Otherwise finish() could win between the check and setStatus(), causing
	// a completed job to be relabelled as cancelled.
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.Finished {
		return false
	}
	if j.cancel != nil {
		j.cancel()
	}
	j.Status = "cancelled"
	return true
}
