package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type lspFileMark struct {
	path   string
	info   os.FileInfo
	ctime  time.Time
	readAt time.Time
}

func lspMarkFile(path string, info os.FileInfo) lspFileMark {
	// Windows os.Stat can defer loading the ID until os.SameFile; capture
	// it now rather than reopening a name that may have been replaced.
	if !os.SameFile(info, info) {
		return lspFileMark{}
	}
	return lspFileMark{path: path, info: info, ctime: lspCTime(info), readAt: time.Now()}
}

func (m lspFileMark) matches(path string, info os.FileInfo) bool {
	// Coarse filesystems may report the same mtime for two writes in
	// the same tick. Always recheck content for a mark read near that tick.
	// A future mtime is also untrusted and rehashed until the clock catches up.
	return m.path == path && m.info != nil &&
		m.readAt.Sub(m.info.ModTime()) >= 2*time.Second &&
		m.ctime.Equal(lspCTime(info)) &&
		m.info.Size() == info.Size() && m.info.ModTime().Equal(info.ModTime()) &&
		m.info.Mode() == info.Mode() && os.SameFile(m.info, info)
}

func (m lspFileMark) fingerprint() string {
	if m.info == nil {
		return ""
	}
	dev, ino := lspFileID(m.info)
	return fmt.Sprintf("%d/%d/%d/%s/%s/%d", dev, ino, m.info.Size(),
		m.info.ModTime().UTC().Format(time.RFC3339Nano), m.ctime.UTC().Format(time.RFC3339Nano), m.info.Mode())
}

type lspCachedFile struct {
	mark    lspFileMark
	digest  [32]byte
	targets []string
	size    int64
}

type lspInputCache struct {
	mu            sync.Mutex
	binary, md    lspCachedFile
	meta          lspMetadata
	metaErr       error
	includeFiles  map[string]lspCachedFile
	includeBytes  int
	digestReads   int // increment only on actual shared-input reads (regression oracle)
	metadataLoads int // successful file reads that require JSON decoding
}

var lspIncludeBudget = errors.New("include byte budget exhausted")

type lspSharedDigests struct {
	analyzer, metadata           [32]byte
	analyzerError, metadataError string
	analyzerMark, metadataMark   string
}

func (c *lspInputCache) shared(cfg lspAnalysisConfig) (lspSharedDigests, lspMetadata, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out lspSharedDigests
	if cfg.analyzer != "" {
		if err := c.readAnalyzerLocked(cfg.analyzer); err != nil {
			out.analyzerError = err.Error()
		} else {
			out.analyzer = c.binary.digest
			out.analyzerMark = c.binary.mark.fingerprint()
		}
	}
	if cfg.metadata == "" {
		return out, lspMetadata{}, nil
	}
	meta, err := c.readMetadataLocked(cfg.metadata)
	if err != nil {
		out.metadataError = err.Error()
	}
	if c.md.mark.path == cfg.metadata {
		out.metadata = c.md.digest
		out.metadataMark = c.md.mark.fingerprint()
	}
	return out, meta, err
}

func (c *lspInputCache) metadata(path string) (lspMetadata, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readMetadataLocked(path)
}

func (c *lspInputCache) readAnalyzerLocked(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if c.binary.mark.matches(path, info) {
		return nil
	}
	mark := lspMarkFile(path, info)
	c.digestReads++
	digest, err := lspFileDigest(path, 128<<20)
	if err != nil {
		return err
	}
	c.binary.mark = mark
	copy(c.binary.digest[:], digest)
	return nil
}

func (c *lspInputCache) readMetadataLocked(path string) (lspMetadata, error) {
	var empty lspMetadata
	info, err := os.Stat(path)
	if err != nil {
		return empty, err
	}
	if c.md.mark.matches(path, info) {
		return c.meta, c.metaErr
	}
	mark := lspMarkFile(path, info)
	c.digestReads++
	data, err := lspReadRegular(path, 64<<20)
	if err != nil {
		return empty, err
	}
	digest := sha256.Sum256(data)
	if c.md.mark.info == nil || c.md.digest != digest {
		c.metadataLoads++
		c.meta = empty
		c.metaErr = json.Unmarshal(data, &c.meta)
		if c.metaErr == nil && bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			c.metaErr = errors.New("expected a metadata object")
		}
	}
	c.md.mark, c.md.digest = mark, digest
	return c.meta, c.metaErr
}

// A dependency's stat key is checked before reading and the size budget is
// checked even on cache hits. Cache component digests, not raw source text.
func (c *lspInputCache) included(path string, remaining int64) (lspCachedFile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return lspCachedFile{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > lspSourceLimit {
		return lspCachedFile{}, fmt.Errorf("%s is not a regular file of at most %d bytes", filepath.Base(path), lspSourceLimit)
	}
	if info.Size() > remaining {
		return lspCachedFile{}, lspIncludeBudget
	}
	if f, ok := c.includeFiles[path]; ok && f.mark.matches(path, info) && f.size <= remaining {
		return f, nil
	}
	mark := lspMarkFile(path, info)
	data, err := lspReadRegular(path, min(remaining, lspSourceLimit))
	if err != nil {
		return lspCachedFile{}, err
	}
	f := lspCachedFile{
		mark:    mark,
		digest:  sha256.Sum256(data),
		targets: lspLiteralIncludes(string(data)),
		size:    int64(len(data)),
	}
	var size int
	for _, target := range f.targets {
		size += len(target) + 32
	}
	if len(c.includeFiles) >= 1024 || c.includeBytes+size > 16<<20 {
		c.includeFiles = nil
		c.includeBytes = 0
	}
	if c.includeFiles == nil {
		c.includeFiles = make(map[string]lspCachedFile)
	}
	c.includeBytes += size
	c.includeFiles[path] = f
	return f, nil
}
