//go:build integration

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// These tests talk to the real Hugging Face Hub. They are excluded from normal
// runs (build tag integration), so a unit-test run never needs the network.
//
//	go test -tags integration -run TestLiveHF -v
func TestLiveHFRepo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repo, err := fetchHFRepo(ctx, "ggml-org/gemma-3-1b-it-GGUF", hfToken())
	if err != nil {
		t.Fatalf("live repo: %v", err)
	}
	files := hfGGUFFiles(repo)
	if len(files) == 0 {
		t.Fatalf("no GGUF files found in %s", repo.ID)
	}
	for _, f := range files {
		if f.Size <= 0 || f.SHA256 == "" {
			t.Errorf("missing size/hash for %s: %+v", f.Path, f)
		}
	}
	t.Logf("found %d GGUF files, first %q (%d bytes)", len(files), files[0].Path, files[0].Size)
}

// TestLiveHFDownload streams a small real file. The smallest GGUF in a public
// repo is hundreds of MB, too big for a test, so this uses a small text file
// from the same repository. It is the same downloader (stream, progress,
// size and SHA check) that handles GGUF files.
func TestLiveHFDownload(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	repo, err := fetchHFRepo(ctx, "ggml-org/gemma-3-1b-it-GGUF", hfToken())
	if err != nil {
		t.Fatalf("live repo: %v", err)
	}
	var target *hfFile
	for i, f := range repo.Files {
		if f.Size > 0 && f.Size < 1<<20 {
			target = &repo.Files[i]
			break
		}
	}
	if target == nil {
		t.Skip("no small file in the repository")
	}
	dir := t.TempDir()
	var last int64
	res, err := downloadHF(ctx, repo.ID, repo.Revision, *target, dir, hfToken(), func(done, total int64) {
		last = done
	})
	if err != nil {
		t.Fatalf("live download: %v", err)
	}
	if last != res.Size || res.Size != target.Size {
		t.Errorf("size mismatch: progress=%d result=%d metadata=%d", last, res.Size, target.Size)
	}
	if fi, err := os.Stat(filepath.Join(dir, filepath.Base(target.Path))); err != nil || fi.Size() != target.Size {
		t.Errorf("downloaded file wrong: %v %v", fi, err)
	}
	t.Logf("downloaded %s (%d bytes, sha256 %s)", target.Path, res.Size, res.SHA256[:12])
}
