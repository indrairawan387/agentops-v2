package hub

import (
	"errors"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Read-only project file index + whitelisted text preview (PRD 5.7).
//
// Safety rules:
//   - FileRoot empty => no file is ever exposed (safe empty index).
//   - Only relative paths inside the resolved root are accepted.
//   - Symlinks whose target escapes the root are rejected.
//   - Credential/secret names are rejected even when the extension is allowed.
//   - Preview is always served as text/plain with the content HTML-escaped, so
//     HTML/SVG is never rendered or executed by the browser.

var (
	errFileRootUnset = errors.New("file root not configured")
	errFileBadPath   = errors.New("invalid file path")
	errFileForbidden = errors.New("file forbidden")
	errFileNotFound  = errors.New("file not found")
	errFileTooLarge  = errors.New("file too large")
)

// previewExtensions is the explicit text whitelist. SVG is intentionally absent.
var previewExtensions = []string{".md", ".txt", ".json", ".go", ".ts", ".js", ".css", ".html"}

var previewExtensionLookup = func() map[string]bool {
	m := make(map[string]bool, len(previewExtensions))
	for _, ext := range previewExtensions {
		m[ext] = true
	}
	return m
}()

// isSecretFileName reports whether a basename looks like a credential/secret.
func isSecretFileName(name string) bool {
	n := strings.ToLower(filepath.Base(name))
	if n == ".env" || strings.HasPrefix(n, ".env.") || strings.HasSuffix(n, ".env") {
		return true
	}
	if strings.Contains(n, "token") || strings.Contains(n, "secret") {
		return true
	}
	// The generated bootstrap code must never be previewable as a text file.
	if strings.Contains(n, "bootstrap") {
		return true
	}
	if strings.HasSuffix(n, ".pem") || strings.HasSuffix(n, ".key") {
		return true
	}
	if n == "id_rsa" || strings.HasPrefix(n, "id_rsa.") || strings.HasPrefix(n, "id_rsa_") {
		return true
	}
	return false
}

// resolvedFileRoot returns the symlink-resolved absolute file root.
func (h *Hub) resolvedFileRoot() (string, error) {
	root := strings.TrimSpace(h.cfg.FileRoot)
	if root == "" {
		return "", errFileRootUnset
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", errFileNotFound
	}
	return real, nil
}

func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// resolvePreviewFile validates an untrusted relative path and returns the
// resolved on-disk file. The caller must only read this path.
func (h *Hub) resolvePreviewFile(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", errFileBadPath
	}
	if filepath.IsAbs(rel) {
		return "", errFileBadPath
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", errFileBadPath
	}

	root, err := h.resolvedFileRoot()
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(root, clean)
	real, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", errFileNotFound
	}
	if !withinRoot(root, real) {
		return "", errFileForbidden
	}
	if isSecretFileName(real) {
		return "", errFileForbidden
	}
	if !previewExtensionLookup[strings.ToLower(filepath.Ext(real))] {
		return "", errFileForbidden
	}
	info, err := os.Stat(real)
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		return "", errFileNotFound
	}
	return real, nil
}

const maxFileIndexEntries = 2000

// indexFiles walks the configured root and returns only safe, whitelisted files.
func (h *Hub) indexFiles() ([]FileEntry, bool, error) {
	root, err := h.resolvedFileRoot()
	if err != nil {
		if errors.Is(err, errFileRootUnset) {
			return []FileEntry{}, false, nil
		}
		return nil, true, err
	}

	entries := make([]FileEntry, 0, 64)
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if len(entries) >= maxFileIndexEntries {
			return filepath.SkipAll
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}

		real := path
		if d.Type()&os.ModeSymlink != 0 {
			r, linkErr := filepath.EvalSymlinks(path)
			if linkErr != nil || !withinRoot(root, r) {
				return nil
			}
			real = r
		}
		info, statErr := os.Stat(real)
		if statErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if isSecretFileName(real) {
			return nil
		}
		if !previewExtensionLookup[strings.ToLower(filepath.Ext(real))] {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		entries = append(entries, FileEntry{
			Path:       filepath.ToSlash(rel),
			Name:       filepath.Base(rel),
			Size:       info.Size(),
			ModifiedAt: info.ModTime().UTC(),
		})
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, filepath.SkipAll) {
		return nil, true, walkErr
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, true, nil
}

func (h *Hub) handleWebFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	files, configured, err := h.indexFiles()
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "WEB_FILE_INDEX_FAILED", "cannot index files")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": map[string]interface{}{
			"root_configured":    configured,
			"files":              files,
			"count":              len(files),
			"preview_extensions": previewExtensions,
			"read_only":          true,
		},
	})
}

func (h *Hub) handleWebFilePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	rel := r.URL.Query().Get("path")
	if rel == "" {
		rel = r.URL.Query().Get("file")
	}
	real, err := h.resolvePreviewFile(rel)
	if err != nil {
		switch {
		case errors.Is(err, errFileBadPath):
			h.writeError(w, http.StatusBadRequest, ErrBadRequest, "invalid path")
		case errors.Is(err, errFileRootUnset), errors.Is(err, errFileForbidden):
			h.writeError(w, http.StatusForbidden, "WEB_FORBIDDEN", "file not allowed")
		default:
			h.writeError(w, http.StatusNotFound, ErrNotFound, "file not found")
		}
		return
	}

	maxBytes := h.cfg.FilePreviewMaxBytes
	if maxBytes <= 0 {
		maxBytes = 256 * 1024
	}
	f, err := os.Open(real)
	if err != nil {
		h.writeError(w, http.StatusNotFound, ErrNotFound, "file not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		h.writeError(w, http.StatusNotFound, ErrNotFound, "file not found")
		return
	}
	if info.Size() > int64(maxBytes) {
		h.writeError(w, http.StatusRequestEntityTooLarge, "WEB_FILE_TOO_LARGE", "file exceeds preview size limit")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "WEB_FILE_READ_FAILED", "cannot read file")
		return
	}
	if len(raw) > maxBytes {
		h.writeError(w, http.StatusRequestEntityTooLarge, "WEB_FILE_TOO_LARGE", "file exceeds preview size limit")
		return
	}

	// Always text/plain + nosniff + sandbox: HTML/SVG must never execute.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, html.EscapeString(string(raw)))
}
