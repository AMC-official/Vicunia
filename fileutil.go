package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExpandPath turns a path the user typed into a full path. It understands
// "~", "~/notes.txt" and "~\\notes.txt" (Windows) and uses the home folder
// that Go reports for this machine, so it works on every operating system.
func ExpandPath(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", errors.New("the file path is empty")
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errors.New("cannot find your home folder")
		}
		if p == "~" {
			return filepath.Clean(home), nil
		}
		p = filepath.Join(home, p[2:])
	}
	// filepath.Clean uses the separator of this system, never a fixed "/" or "\\".
	return filepath.Clean(p), nil
}

// looksBinary tells a text file from a binary one. Text files never hold a NUL
// byte, so one in the first block is enough to refuse the file.
func looksBinary(data []byte) bool {
	limit := len(data)
	if limit > 8192 {
		limit = 8192
	}
	for _, b := range data[:limit] {
		if b == 0 {
			return true
		}
	}
	return false
}

// ReadEditableFile reads a text file for the editor. It refuses binary files
// and turns Windows line endings into plain newlines, so the cursor and the
// line count are the same on every system.
func ReadEditableFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", readableError(err)
	}
	if looksBinary(data) {
		return "", fmt.Errorf("%s looks like a binary file, so it cannot be opened as text", filepath.Base(path))
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return text, nil
}

// readableError gives a short message for the errors a user can meet when
// they pick a file.
func readableError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("the file does not exist")
	}
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("permission denied: %v", err)
	}
	return err
}

// SaveTextFile writes the text to the path. It makes the folder first, so a
// new file in a new folder works. It keeps the permissions of a file that is
// already there and writes the new text to a temporary file before the swap,
// so a crash in the middle cannot leave half a file.
func SaveTextFile(path, text string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("there is no file name to save to")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot make the folder %s: %v", dir, err)
	}
	perm := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".alpaca-*")
	if err != nil {
		return fmt.Errorf("cannot write in %s: %v", dir, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("cannot save %s: %v", filepath.Base(path), err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("cannot save %s: %v", filepath.Base(path), err)
	}
	_ = os.Chmod(tmpName, perm)
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		// Some systems (Windows) cannot swap a file that way: write it in place.
		if werr := os.WriteFile(path, []byte(text), perm); werr != nil {
			return fmt.Errorf("cannot save %s: %v", filepath.Base(path), readableError(werr))
		}
	}
	return nil
}

// CopyToTemp copies the file to a temporary file with the same extension and
// returns its path. The editor works on the copy, so the original file stays
// as it is until the user saves and attaches the result.
func CopyToTemp(path string) (string, error) {
	src, err := os.Open(path)
	if err != nil {
		return "", readableError(err)
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "alpaca-*"+filepath.Ext(path))
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}
