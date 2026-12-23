package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

// Do not trust the phone to choose a path independently of the reply. Require
// the complete link destination or an absolute path with token boundaries.
func replyMentions(text, ref string, absolute bool) bool {
	if ref == "" || len(ref) > 8192 || !utf8.ValidString(ref) || strings.ContainsAny(ref, "\r\n\x00") {
		return false
	}
	if matchRef(text, ref, absolute) {
		return true
	}
	unescaped := strings.NewReplacer("\\(", "(", "\\)", ")", "\\[", "[", "\\]", "]", "\\_", "_").Replace(text)
	return unescaped != text && matchRef(unescaped, ref, absolute)
}
func matchRef(text, ref string, absolute bool) bool {
	for start := 0; start < len(text); {
		offset := strings.Index(text[start:], ref)
		if offset < 0 {
			break
		}
		offset += start
		start = offset + len(ref)
		left, right := text[:offset], text[start:]
		if (strings.HasSuffix(left, "](") && (strings.HasPrefix(right, ")") || strings.HasPrefix(right, " \"") || strings.HasPrefix(right, " '"))) ||
			(strings.HasSuffix(left, "](<") && strings.HasPrefix(right, ">")) {
			return true
		}
		if !absolute {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(left)
		after, n := utf8.DecodeRuneInString(right)
		if left != "" && !unicode.IsSpace(before) && !strings.ContainsRune("([{<=\"'\x60（【“‘：", before) {
			continue
		}
		if right == "" || strings.ContainsRune(")]}>\"'\x60）】”，。；、！", after) || unicode.IsSpace(after) ||
			(strings.ContainsRune(".,;!", after) && (len(right) == n || unicode.IsSpace(rune(right[n])))) {
			return true
		}
	}
	return false
}

var lineSuffix = regexp.MustCompile(":[0-9]+(:[0-9]+)?$")

func fileRef(ref string) string {
	path, _, _ := strings.Cut(ref, "#")
	path, _, _ = strings.Cut(path, "?")
	path = filepath.ToSlash(path)
	if strings.HasPrefix(strings.ToLower(path), "file:") {
		u, err := url.Parse(path)
		if err != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) || u.User != nil || u.Opaque != "" {
			return ""
		}
		path = u.Path
	} else if decoded, err := url.PathUnescape(path); err == nil {
		path = decoded
	}
	path = filepath.ToSlash(path)
	if len(path) >= 4 && path[0] == '/' && path[2] == ':' && path[3] == '/' {
		path = path[1:]
	}
	return filepath.FromSlash(lineSuffix.ReplaceAllString(path, ""))
}

func localDrive(path string) bool {
	return len(path) >= 3 && ((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) && path[1] == ':' && path[2] == '\\'
}

func (s *service) projectFolder(ctx context.Context, projectID string) string {
	if projectID == "" {
		return ""
	}
	var page struct {
		Project struct {
			ID    string
			Roots []struct{ Path string }
		}
	}
	if s.call(ctx, "project/read", object{"projectId": projectID}, &page) != nil ||
		page.Project.ID != projectID || len(page.Project.Roots) != 1 {
		return ""
	}
	dir := filepath.Clean(page.Project.Roots[0].Path)
	if !localDrive(dir) || len(dir) <= 3 {
		return ""
	}
	return dir
}

func (s *service) resolveReply(ctx context.Context, q request, ref string, t thread) (string, string, error) {
	path := fileRef(ref)
	abs := localDrive(path)
	if path == "" || (!abs && !filepath.IsLocal(path)) {
		return "", "", fs.ErrPermission
	}
	e, _, err := s.original(ctx, q)
	if err != nil {
		return "", "", err
	}
	if e.Item.Type != "agentMessage" || !replyMentions(e.Item.Text, ref, abs) {
		return "", "", fs.ErrPermission
	}
	if abs {
		return filepath.Clean(path), "", nil
	}
	// A mutable working directory is not an authority for relative links.
	var base string
	if t.ProjectID != "" {
		base = s.projectFolder(ctx, t.ProjectID)
	} else {
		if t.Path == "" {
			t, err = s.read(ctx, q.ID)
			if err != nil || t.ProjectID != "" {
				return "", "", fs.ErrPermission
			}
		}
		base = replyDirectory(ctx, s.projectionHome, t, q)
	}
	if base == "" {
		return "", "", fs.ErrPermission
	}
	return filepath.Join(base, path), base, nil
}

var assetTypes = map[string]string{
	".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".bmp": "image/bmp", ".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon",
	".heic": "image/heic", ".heif": "image/heif", ".tif": "image/tiff", ".tiff": "image/tiff",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf", ".eot": "application/vnd.ms-fontobject",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".aac": "audio/aac", ".flac": "audio/flac",
	".oga": "audio/ogg", ".opus": "audio/ogg", ".ogg": "audio/ogg", ".weba": "audio/webm",
	".mp4": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska",
	".m4v": "video/mp4", ".avi": "video/x-msvideo", ".3gp": "video/3gpp", ".ogv": "video/ogg", ".vtt": "text/vtt",
}

func linkedMIME(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if t := assetTypes[ext]; t != "" {
		return t
	}
	switch ext {
	case ".html", ".htm":
		return "text/html"
	case ".md", ".markdown":
		return "text/markdown"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".zip":
		return "application/zip"
	case ".7z":
		return "application/x-7z-compressed"
	case ".rar":
		return "application/vnd.rar"
	case ".epub":
		return "application/epub+zip"
	case ".pdf":
		return "application/pdf"
	case ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".go", ".py", ".java", ".kt", ".rs", ".c", ".cpp", ".h", ".cs", ".sh", ".bat", ".ps1", ".cmd", ".sql", ".log", ".txt", ".yaml", ".yml", ".toml", ".ini", ".jsonl", ".diff", ".patch":
		return "text/plain"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return strings.SplitN(t, ";", 2)[0]
	}
	return "application/octet-stream"
}

func underDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

// Static previews may read media, styles and fonts, never arbitrary neighboring
// documents. Permit sibling asset directories but not a whole drive or profile.
func (s *service) previewAsset(ctx context.Context, projectID, doc, path string) bool {
	switch linkedMIME(doc) {
	case "text/html", "image/svg+xml":
	default:
		return false
	}
	if !localDrive(path) || assetTypes[strings.ToLower(filepath.Ext(path))] == "" {
		return false
	}
	dir := filepath.Dir(doc)
	if len(dir) > 3 && underDir(dir, path) {
		return true
	}
	parent := filepath.Dir(dir)
	if strings.Count(parent, "\\") >= 2 && !strings.EqualFold(parent, os.Getenv("USERPROFILE")) && underDir(parent, path) {
		return true
	}
	base := s.projectFolder(ctx, projectID)
	return base != "" && underDir(base, doc) && underDir(base, path)
}

// Open relative to a local drive and compare the final handle, not just the
// requested string. Reject device names, ADS, UNC, junction and symlink aliases.
func openLocal(path string) (*os.File, fs.FileInfo, error) {
	if !localDrive(path) || len(path) == 3 || !filepath.IsLocal(path[3:]) || strings.ContainsAny(path[3:], ":\x00") {
		return nil, nil, fs.ErrPermission
	}
	drive, _ := windows.UTF16PtrFromString(path[:3])
	switch windows.GetDriveType(drive) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_CDROM, windows.DRIVE_RAMDISK:
	default:
		return nil, nil, fs.ErrPermission
	}
	root, err := os.OpenRoot(path[:3])
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	file, err := root.Open(path[3:])
	if err != nil {
		return nil, nil, err
	}
	st, err := file.Stat()
	buf := make([]uint16, 32768)
	n, e := windows.GetFinalPathNameByHandle(windows.Handle(file.Fd()), &buf[0], uint32(len(buf)), 0)
	if err != nil || !st.Mode().IsRegular() || e != nil || n >= uint32(len(buf)) ||
		!strings.EqualFold(strings.TrimPrefix(windows.UTF16ToString(buf[:n]), "\\\\?\\"), path) {
		file.Close()
		return nil, nil, fs.ErrPermission
	}
	return file, st, nil
}

func fileError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrPermission):
		http.Error(w, "Access denied.", 403)
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "File not found.", 404)
	case errors.Is(err, changed):
		http.Error(w, "The original reply changed.", 409)
	default:
		http.Error(w, "File unavailable.", 503)
	}
}

func (a api) serveFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if (r.Method != "GET" && r.Method != "HEAD") || r.Header.Get("Origin") != "" {
		http.Error(w, "Use the paired app.", 405)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		http.Error(w, "Pairing required.", 401)
		return
	}
	if status := a.access(token); status != 200 {
		if status == 401 {
			w.Header().Set("X-CoDirex-Pairing", "unpaired")
		}
		http.Error(w, "Pairing unavailable.", status)
		return
	}
	v, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !uuid.MatchString(v.Get("thread")) || v.Get("item") == "" || v.Get("turn") == "" || v.Get("path") == "" {
		http.Error(w, "Invalid reference.", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	q := request{ID: v.Get("thread"), ItemID: v.Get("item"), TurnID: v.Get("turn")}
	var page threadPage
	params := recentThreadParams(1)
	params["includedThreadIds"] = []string{q.ID}
	err = a.call(ctx, "thread/list", params, &page)
	if err != nil {
		fileError(w, err)
		return
	}
	if len(page.Data) != 1 || page.Data[0].ID != q.ID {
		fileError(w, fs.ErrPermission)
		return
	}
	projectID := page.Data[0].ProjectID
	path, base, err := a.resolveReply(ctx, q, v.Get("path"), page.Data[0])
	if err != nil {
		fileError(w, err)
		return
	}
	if resource := v.Get("resource"); resource != "" {
		linked, _, err := openLocal(path)
		if err != nil {
			fileError(w, err)
			return
		}
		linked.Close()
		if strings.HasPrefix(resource, "/") && localDrive(filepath.FromSlash(resource[1:])) {
			resource = resource[1:]
		}
		asset := filepath.Clean(resource)
		// A projectless relative document must not grant access above its turn directory.
		if projectID == "" && base != "" && !underDir(base, asset) {
			fileError(w, fs.ErrPermission)
			return
		}
		if !a.previewAsset(ctx, projectID, path, asset) {
			fileError(w, fs.ErrPermission)
			return
		}
		path = asset
	}
	f, st, err := openLocal(path)
	if err != nil {
		fileError(w, err)
		return
	}
	defer f.Close()
	if !a.allowed(token) {
		http.Error(w, "Pairing unavailable.", 401)
		return
	}
	w.Header().Set("Content-Type", linkedMIME(path))
	w.Header().Set("X-CoDirex-Path", url.PathEscape(filepath.ToSlash(path)))
	w.Header().Set("ETag", fmt.Sprintf("\"%x-%x\"", st.ModTime().UnixNano(), st.Size()))
	http.ServeContent(w, r, st.Name(), st.ModTime(), &pairedReader{File: f, api: a, token: token, writer: w})
}

// Large media may outlive an ordinary API call. Renew the write deadline only
// during active transfers, and stop promptly when the phone is unpaired.
type pairedReader struct {
	*os.File
	api    api
	token  string
	writer http.ResponseWriter
	next   time.Time
}

func (p *pairedReader) Read(b []byte) (int, error) {
	if time.Now().After(p.next) {
		if !p.api.allowed(p.token) {
			return 0, fs.ErrPermission
		}
		_ = http.NewResponseController(p.writer).SetWriteDeadline(time.Now().Add(45 * time.Second))
		p.next = time.Now().Add(time.Second)
	}
	return p.File.Read(b)
}
