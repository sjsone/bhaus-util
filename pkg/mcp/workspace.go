package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
)

// Every filesystem operation goes through a pinned os.Root, including glob expansion and the final rename. Resolving a string path alone is insufficient when another process can replace a directory with a symlink.
type workspaceFS struct {
	path  string
	alias string
	root  *os.Root
}

func openWorkspace(path string) (*workspaceFS, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("--workspace is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	alias := abs
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	dir, err := root.Open(".")
	if err == nil {
		_, err = dir.ReadDir(1)
		dir.Close()
		if err == io.EOF {
			err = nil
		}
	}
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("workspace is not accessible: %w", err)
	}
	return &workspaceFS{path: abs, alias: alias, root: root}, nil
}

func localPath(path string) (string, *tools.Failure) {
	if path == "" || strings.ContainsRune(path, 0) || filepath.IsAbs(path) || !filepath.IsLocal(path) {
		return "", failure("invalid_path", "path must be relative to and contained in the workspace")
	}
	return filepath.Clean(path), nil
}

// Resolve even absolute symlinks that point within the workspace. os.Root still guards the subsequent open against replacements made during this traversal.
func (w *workspaceFS) resolve(path string) (string, *tools.Failure) {
	name, problem := localPath(path)
	if problem != nil {
		return "", problem
	}
	remaining := strings.Split(filepath.ToSlash(name), "/")
	var resolved []string
	links := 0
	for len(remaining) > 0 {
		part := remaining[0]
		remaining = remaining[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if len(resolved) == 0 {
				return "", failure("invalid_path", "symlink leaves the workspace")
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		candidate := filepath.Join(append(append([]string(nil), resolved...), part)...)
		info, err := w.root.Lstat(candidate)
		if err != nil {
			return "", failure("file_unreadable", "%v", err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			resolved = append(resolved, part)
			continue
		}
		links++
		if links > 40 {
			return "", failure("invalid_path", "too many symlinks")
		}
		destination, err := w.root.Readlink(candidate)
		if err != nil {
			return "", failure("file_unreadable", "%v", err)
		}
		if filepath.IsAbs(destination) {
			original := destination
			destination, err = filepath.Rel(w.path, original)
			if err != nil || !filepath.IsLocal(destination) {
				destination, err = filepath.Rel(w.alias, original)
			}
			if err != nil || !filepath.IsLocal(destination) {
				return "", failure("invalid_path", "symlink leaves the workspace")
			}
			resolved = nil
		}
		remaining = append(strings.Split(filepath.ToSlash(destination), "/"), remaining...)
	}
	if len(resolved) == 0 {
		return ".", nil
	}
	return filepath.Join(resolved...), nil
}

func (w *workspaceFS) read(path string) (string, []byte, *tools.Failure) {
	name, problem := w.resolve(path)
	if problem != nil {
		return "", nil, problem
	}
	info, err := w.root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, failure("file_unreadable", "path is not a readable regular file")
	}
	file, err := w.root.Open(name)
	if err != nil {
		return "", nil, failure("file_unreadable", "%v", err)
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, failure("file_unreadable", "path is not a readable regular file")
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return "", nil, failure("file_unreadable", "%v", err)
	}
	return filepath.ToSlash(name), content, nil
}

func revision(content []byte) string {
	hash := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(hash[:])
}

func failure(code, message string, args ...any) *tools.Failure {
	return &tools.Failure{Code: code, Message: fmt.Sprintf(message, args...)}
}

func conflict(current string) *tools.Failure {
	return &tools.Failure{Code: "revision_conflict", Message: "document changed; read it again before editing", CurrentRevision: &current}
}

// The caller serializes mutations. Pin the destination's parent while staging and replacing the file and check its contents again immediately before rename.
func (w *workspaceFS) atomicReplace(ctx context.Context, name, expected string, content []byte) *tools.Failure {
	parent, err := w.root.OpenRoot(filepath.Dir(filepath.FromSlash(name)))
	if err != nil {
		return failure("write_failed", "%v", err)
	}
	defer parent.Close()
	base := filepath.Base(name)
	info, err := parent.Lstat(base)
	if err != nil || !info.Mode().IsRegular() {
		return failure("write_failed", "destination is no longer a regular file")
	}
	tempName := ".bhaus-mcp-" + rand.Text()
	file, err := parent.OpenFile(tempName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return failure("write_failed", "%v", err)
	}
	defer parent.Remove(tempName)
	_, writeErr := file.Write(content)
	if writeErr == nil {
		writeErr = file.Chmod(info.Mode().Perm())
	}
	closeErr := file.Close()
	if writeErr != nil {
		return failure("write_failed", "%v", writeErr)
	}
	if closeErr != nil {
		return failure("write_failed", "%v", closeErr)
	}
	currentInfo, err := parent.Lstat(base)
	if err != nil || !currentInfo.Mode().IsRegular() || !os.SameFile(info, currentInfo) {
		return failure("revision_conflict", "destination changed during the edit; read it again")
	}
	current, err := parent.ReadFile(base)
	if err != nil {
		return failure("write_failed", "%v", err)
	}
	if hash := revision(current); hash != expected {
		return conflict(hash)
	}
	if err := ctx.Err(); err != nil {
		return failure("write_failed", "edit cancelled before saving: %v", err)
	}
	if err := parent.Rename(tempName, base); err != nil {
		return failure("write_failed", "%v", err)
	}
	return nil
}
