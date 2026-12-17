package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchOllamaVersionSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"version": "0.5.1"})
	}))
	defer srv.Close()

	got, err := fetchOllamaVersion(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got != "0.5.1" {
		t.Fatalf("got %q", got)
	}
	// aliases
	if v, err := fetchVersion(srv.URL); err != nil || v != got {
		t.Fatalf("fetchVersion: %v %q", err, v)
	}
	if v, err := getOllamaVersion(srv.URL); err != nil || v != got {
		t.Fatalf("getOllamaVersion: %v %q", err, v)
	}
}

func TestFetchOllamaVersionInvalidJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not json"))
	}))
	defer srv.Close()

	if _, err := fetchOllamaVersion(srv.URL); err == nil {
		t.Fatal("expected error")
	}
}

func TestFetchOllamaVersionMissingField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{})
	}))
	defer srv.Close()

	if _, err := fetchOllamaVersion(srv.URL); err == nil {
		t.Fatal("expected error")
	}
}

func TestFetchOllamaVersionUnexpectedFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"version": "latest"})
	}))
	defer srv.Close()

	if _, err := fetchOllamaVersion(srv.URL); err == nil {
		t.Fatal("expected error")
	}
}

func TestFetchOllamaVersionHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	if _, err := fetchOllamaVersion(srv.URL); err == nil {
		t.Fatal("expected error")
	}
}

func TestFetchOllamaVersionUnreachable(t *testing.T) {
	if _, err := fetchOllamaVersion("http://127.0.0.1:1"); err == nil {
		t.Fatal("expected error")
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.5.1", "0.5.1", 0},
		{"0.5.0", "0.5.1", -1},
		{"0.6.0", "0.5.9", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.5", "0.5.0", 0},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q,%q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	// aliases
	if compareVersion("1.0.0", "2.0.0") != -1 {
		t.Error("compareVersion alias failed")
	}
	if compareSemver("1.0.0", "2.0.0") != -1 {
		t.Error("compareSemver alias failed")
	}
	if versionCompare("1.0.0", "2.0.0") != -1 {
		t.Error("versionCompare alias failed")
	}
	if semverCompare("1.0.0", "2.0.0") != -1 {
		t.Error("semverCompare alias failed")
	}
	if !versionLess("1.0.0", "2.0.0") {
		t.Error("versionLess failed")
	}
	if !versionGreaterThan("2.0.0", "1.0.0") {
		t.Error("versionGreaterThan failed")
	}
	if !versionEqual("1.0.0", "1.0.0") {
		t.Error("versionEqual failed")
	}
}

func TestOllamaCompatibilityStatus(t *testing.T) {
	if got := ollamaCompatibilityStatus("0.6.0", "0.5.0", nil); got != "compatible" {
		t.Fatalf("got %q", got)
	}
	if got := ollamaCompatibilityStatus("0.4.0", "0.5.0", nil); got != "incompatible" {
		t.Fatalf("got %q", got)
	}
	if got := ollamaCompatibilityStatus("0.6.0", "", nil); got != "unknown" {
		t.Fatalf("got %q", got)
	}
	if got := ollamaCompatibilityStatus("", "0.5.0", nil); got != "unknown" {
		t.Fatalf("got %q", got)
	}
}
