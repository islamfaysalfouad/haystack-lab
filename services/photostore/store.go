package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var (
	ErrNotFound  = errors.New("photo not found")
	ErrInvalidID = errors.New("invalid photo id")

	// Only letters, digits, '-' and '_' (max 64). This also blocks path
	// traversal attempts like "../../etc/passwd".
	idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// DiskStore keeps each photo as one file on local disk.
// Files are sharded into subfolders so no single directory holds millions of files:
//
//	<root>/ab/cd/<id>   (ab, cd = first bytes of sha256(id))
type DiskStore struct {
	root string
}

func NewDiskStore(root string) (*DiskStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	return &DiskStore{root: root}, nil
}

func (s *DiskStore) path(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", ErrInvalidID
	}
	sum := sha256.Sum256([]byte(id))
	h := hex.EncodeToString(sum[:2])
	return filepath.Join(s.root, h[:2], h[2:4], id), nil
}

// Put writes atomically: write to a temp file, then rename.
// A crash mid-write never leaves a half-written photo under the real name.
func (s *DiskStore) Put(id string, data []byte) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, p)
}

func (s *DiskStore) Get(id string) ([]byte, error) {
	p, err := s.path(id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

func (s *DiskStore) Delete(id string) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}
