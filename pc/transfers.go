package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const normalUpload = 32 << 20
const chunkUpload = 512 << 20
const chunkSize = 4 << 20

// Only authenticated uploads enter this store. A token-bound ID is consumed
// once, after the exact byte count and the phone's SHA-256 both match.
type transfer struct {
	path          string
	size, offset  int64
	digest        hash.Hash
	chunked, busy bool
	touched       time.Time
}
type transferStore struct {
	sync.Mutex
	items    map[string]*transfer
	reserved int64
}

func transferKey(token, id string) string {
	return fmt.Sprintf("%x/%s", sha256.Sum256([]byte(token)), id)
}
func (s *transferStore) drop(key string, t *transfer) {
	delete(s.items, key)
	s.reserved -= t.size
}
func (s *transferStore) expire(key string, t *transfer) {
	s.Lock()
	defer s.Unlock()
	if s.items[key] != t {
		return
	}
	if t.busy || time.Since(t.touched) < 15*time.Minute {
		time.AfterFunc(time.Minute, func() { s.expire(key, t) })
		return
	}
	s.drop(key, t)
	os.Remove(t.path)
}
func (s *transferStore) receive(r *http.Request, token string) (int, object) {
	id := r.Header.Get("X-Upload-ID")
	offset, e1 := strconv.ParseInt(r.Header.Get("X-Upload-Offset"), 10, 64)
	size, e2 := strconv.ParseInt(r.Header.Get("X-Upload-Size"), 10, 64)
	chunked := r.Header.Get("X-Upload-Mode") == "chunks"
	n := r.ContentLength
	if !uuid.MatchString(id) || e1 != nil || e2 != nil || offset < 0 || size <= 0 || size > chunkUpload || offset >= size || n <= 0 || n > size-offset || (!chunked && (offset != 0 || size > normalUpload || n != size)) || (chunked && n != min(int64(chunkSize), size-offset)) {
		return fail(400, "Invalid upload size or offset.")
	}
	key := transferKey(token, id)
	s.Lock()
	if s.items == nil {
		s.items = map[string]*transfer{}
	}
	t := s.items[key]
	if t == nil && offset == 0 {
		if len(s.items) >= 32 || s.reserved+size > 2*chunkUpload {
			s.Unlock()
			return fail(409, "Computer upload space is busy. Try again later.")
		}
		base, err := attachmentRoot()
		if err != nil || os.MkdirAll(base, 0700) != nil {
			s.Unlock()
			return fail(507, "Cannot prepare upload storage.")
		}
		f, err := os.CreateTemp(base, ".incoming-*")
		if err != nil {
			s.Unlock()
			return fail(507, "Cannot stage file on computer.")
		}
		f.Close()
		t = &transfer{path: f.Name(), digest: sha256.New(), size: size, chunked: chunked}
		s.items[key] = t
		s.reserved += size
		time.AfterFunc(15*time.Minute, func() { s.expire(key, t) })
	}
	if t == nil || t.busy || t.offset != offset || size != t.size || chunked != t.chunked {
		s.Unlock()
		return fail(409, "Upload changed. Select the file again.")
	}
	t.busy = true
	s.Unlock()
	f, err := os.OpenFile(t.path, os.O_WRONLY|os.O_APPEND, 0600)
	if err == nil {
		_, err = io.CopyN(io.MultiWriter(f, t.digest), r.Body, n)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	s.Lock()
	defer s.Unlock()
	if err != nil {
		s.drop(key, t)
		os.Remove(t.path)
		return fail(409, "Upload interrupted. Message not sent.")
	}
	t.touched = time.Now()
	t.busy = false
	t.offset += n
	return 200, object{"offset": t.offset}
}
func (s *transferStore) claim(token string, q *request) error {
	s.Lock()
	defer s.Unlock()
	claimed := map[string]*transfer{}
	for i, f := range q.Files {
		if f.UploadID == "" {
			continue
		}
		key := transferKey(token, f.UploadID)
		t := s.items[key]
		if t == nil || t.busy || claimed[key] != nil || len(f.Data) != 0 || t.offset != t.size || fmt.Sprintf("%x", t.digest.Sum(nil)) != f.Checksum {
			return errors.New("Incomplete or expired upload. Message not sent.")
		}
		claimed[key] = t
		q.Files[i].stage = t
	}
	for key, t := range claimed {
		s.drop(key, t)
	}
	return nil
}

// A crash loses all in-memory IDs. Only remove old, task-owned staging files.
func expireIncoming(now time.Time) {
	root, err := attachmentRoot()
	if err != nil {
		return
	}
	paths, _ := filepath.Glob(filepath.Join(root, ".incoming-*"))
	for _, p := range paths {
		if _, err := strconv.ParseUint(filepath.Base(p)[len(".incoming-"):], 10, 32); err != nil {
			continue
		}
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > 24*time.Hour {
			os.Remove(p)
		}
	}
}
