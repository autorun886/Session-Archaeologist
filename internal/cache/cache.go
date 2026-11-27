// Package cache stores disposable, bounded metadata. It never owns source history.
package cache

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const magic = "SACACHE1"
const marker = ".session-archaeologist-cache"
const ownership = "Session Archaeologist disposable cache v1\n"

var ErrBusy = errors.New("cache maintenance is busy; retry")

type Config struct {
	Dir                                string
	DiskBytes, MemoryBytes, EntryBytes int64
	MaxEntries                         int
	TTL                                time.Duration
}

func Defaults(dir string) Config {
	return Config{dir, 128 << 20, 16 << 20, 8 << 20, 256, 7 * 24 * time.Hour}
}

type Stats struct {
	MemoryHits   int    `json:"memory_hits"`
	DiskHits     int    `json:"disk_hits"`
	Misses       int    `json:"misses"`
	SkippedLarge int    `json:"skipped_large"`
	Evicted      int    `json:"evicted"`
	Reclaimed    int64  `json:"reclaimed_bytes"`
	Errors       int    `json:"errors"`
	LastError    string `json:"last_error,omitempty"`
}
type Status struct {
	Dir            string     `json:"directory"`
	Initialized    bool       `json:"initialized"`
	Entries        int        `json:"entries"`
	DiskBytes      int64      `json:"disk_bytes"`
	TemporaryBytes int64      `json:"temporary_bytes"`
	MemoryBytes    int64      `json:"memory_bytes"`
	Limits         ConfigView `json:"limits"`
	Stats          Stats      `json:"stats"`
}
type ConfigView struct {
	DiskBytes   int64   `json:"disk_bytes"`
	MemoryBytes int64   `json:"memory_bytes"`
	EntryBytes  int64   `json:"entry_uncompressed_bytes"`
	MaxEntries  int     `json:"max_entries"`
	TTLHours    float64 `json:"idle_ttl_hours"`
}
type memoryEntry struct {
	key, stamp string
	data       []byte
	access     time.Time
}
type Manager struct {
	cfg     Config
	mu      sync.Mutex
	lru     *list.List
	entries map[string]*list.Element
	memory  int64
	stats   Stats
}
type header struct {
	Version  int    `json:"version"`
	Key      string `json:"key"`
	Stamp    string `json:"stamp"`
	Size     int64  `json:"size"`
	Checksum string `json:"checksum"`
}

func New(cfg Config) (*Manager, error) {
	root, e := filepath.Abs(cfg.Dir)
	if e != nil {
		return nil, e
	}
	root = filepath.Clean(root)
	if filepath.Dir(root) == root {
		return nil, fmt.Errorf("choose a dedicated cache subdirectory")
	}
	if cfg.DiskBytes < 0 || cfg.MemoryBytes < 0 || cfg.EntryBytes <= 0 || cfg.MaxEntries < 1 || cfg.TTL <= 0 {
		return nil, fmt.Errorf("invalid cache limits")
	}
	cfg.Dir = root
	m := &Manager{cfg: cfg, lru: list.New(), entries: map[string]*list.Element{}}
	return m, nil
}

func (m *Manager) Maintain() {
	if _, e := m.Prune(); e != nil && !errors.Is(e, ErrBusy) {
		m.recordError(e)
	}
}
func (m *Manager) SkipLarge()         { m.mu.Lock(); m.stats.SkippedLarge++; m.mu.Unlock() }
func digest(data []byte) string       { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func Key(namespace, id string) string { return digest([]byte(namespace + "\x00" + id)) }
func validName(name string) bool {
	if len(name) != 68 || !strings.HasSuffix(name, ".sac") {
		return false
	}
	_, e := hex.DecodeString(name[:64])
	return e == nil
}
func (m *Manager) recordError(e error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Errors++
	m.stats.LastError = e.Error()
}
func (m *Manager) Stats() Stats         { m.mu.Lock(); defer m.mu.Unlock(); return m.stats }
func (m *Manager) MaxEntryBytes() int64 { return m.cfg.EntryBytes }
func (m *Manager) owned(create bool) (bool, error) {
	info, e := os.Lstat(m.cfg.Dir)
	if os.IsNotExist(e) {
		if !create {
			return false, nil
		}
		if e = os.MkdirAll(m.cfg.Dir, 0700); e != nil {
			return false, e
		}
	} else if e != nil {
		return false, e
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("cache root must be a real directory")
	}
	path := filepath.Join(m.cfg.Dir, marker)
	f, e := os.Open(path)
	if e == nil {
		b, re := io.ReadAll(io.LimitReader(f, 256))
		f.Close()
		if re != nil {
			return false, re
		}
		if string(b) != ownership {
			return false, fmt.Errorf("cache ownership marker mismatch")
		}
		return true, nil
	}
	if !os.IsNotExist(e) {
		return false, e
	}
	if !create {
		return false, fmt.Errorf("cache directory has no ownership marker")
	}
	entries, e := os.ReadDir(m.cfg.Dir)
	if e != nil {
		return false, e
	}
	if len(entries) > 0 {
		return false, fmt.Errorf("cache directory must be empty or owned by Session Archaeologist")
	}
	f, e = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return false, e
	}
	_, e = f.WriteString(ownership)
	ce := f.Close()
	if e != nil {
		return false, e
	}
	return ce == nil, ce
}
func (m *Manager) memGet(key, stamp string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	el := m.entries[key]
	if el == nil {
		return nil, false
	}
	v := el.Value.(*memoryEntry)
	if v.stamp != stamp || time.Since(v.access) > m.cfg.TTL {
		m.memory -= int64(len(v.data))
		m.lru.Remove(el)
		delete(m.entries, key)
		return nil, false
	}
	v.access = time.Now()
	m.lru.MoveToFront(el)
	m.stats.MemoryHits++
	return bytes.Clone(v.data), true
}
func (m *Manager) memPut(key, stamp string, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el := m.entries[key]; el != nil {
		m.memory -= int64(len(el.Value.(*memoryEntry).data))
		m.lru.Remove(el)
		delete(m.entries, key)
	}
	if int64(len(data)) > m.cfg.MemoryBytes {
		return
	}
	for m.memory+int64(len(data)) > m.cfg.MemoryBytes || len(m.entries) >= m.cfg.MaxEntries {
		el := m.lru.Back()
		if el == nil {
			break
		}
		v := el.Value.(*memoryEntry)
		m.memory -= int64(len(v.data))
		delete(m.entries, v.key)
		m.lru.Remove(el)
	}
	if m.cfg.MemoryBytes == 0 {
		return
	}
	v := &memoryEntry{key, stamp, bytes.Clone(data), time.Now()}
	m.entries[key] = m.lru.PushFront(v)
	m.memory += int64(len(v.data))
}
func (m *Manager) Get(key, stamp string) ([]byte, bool) {
	if b, ok := m.memGet(key, stamp); ok {
		_ = os.Chtimes(filepath.Join(m.cfg.Dir, key+".sac"), time.Now(), time.Now())
		return b, true
	}
	b, ok, e := m.diskGet(key, stamp)
	if e != nil {
		m.recordError(e)
	}
	if ok {
		m.memPut(key, stamp, b)
		m.mu.Lock()
		m.stats.DiskHits++
		m.mu.Unlock()
		return b, true
	}
	m.mu.Lock()
	m.stats.Misses++
	m.mu.Unlock()
	return nil, false
}
func (m *Manager) diskGet(key, stamp string) ([]byte, bool, error) {
	if !validName(key + ".sac") {
		return nil, false, fmt.Errorf("invalid cache key")
	}
	ok, e := m.owned(false)
	if e != nil || !ok {
		return nil, false, e
	}
	path := filepath.Join(m.cfg.Dir, key+".sac")
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, e
	}
	if !info.Mode().IsRegular() || info.Size() > m.cfg.EntryBytes+(64<<10) || time.Since(info.ModTime()) > m.cfg.TTL {
		return nil, false, nil
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, false, nil
	}
	defer f.Close()
	var prefix [12]byte
	if _, e = io.ReadFull(f, prefix[:]); e != nil {
		return nil, false, e
	}
	if string(prefix[:8]) != magic {
		return nil, false, fmt.Errorf("invalid cache format")
	}
	n := binary.LittleEndian.Uint32(prefix[8:])
	if n > 4096 {
		return nil, false, fmt.Errorf("oversized cache header")
	}
	hb := make([]byte, n)
	if _, e = io.ReadFull(f, hb); e != nil {
		return nil, false, e
	}
	var h header
	if e = json.Unmarshal(hb, &h); e != nil {
		return nil, false, e
	}
	if h.Version != 1 || h.Key != key || h.Stamp != stamp || h.Size < 0 || h.Size > m.cfg.EntryBytes {
		return nil, false, nil
	}
	g, e := gzip.NewReader(f)
	if e != nil {
		return nil, false, e
	}
	defer g.Close()
	b, e := io.ReadAll(io.LimitReader(g, m.cfg.EntryBytes+1))
	if e != nil {
		return nil, false, e
	}
	if int64(len(b)) != h.Size || digest(b) != h.Checksum {
		return nil, false, fmt.Errorf("cache checksum or size mismatch")
	}
	_ = os.Chtimes(path, time.Now(), time.Now())
	return b, true, nil
}

func (m *Manager) Put(key, stamp string, data []byte) bool {
	if !validName(key + ".sac") {
		m.recordError(fmt.Errorf("invalid cache key"))
		return false
	}
	if int64(len(data)) > m.cfg.EntryBytes {
		m.mu.Lock()
		m.stats.SkippedLarge++
		m.mu.Unlock()
		return false
	}
	var compressed bytes.Buffer
	g, _ := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	_, e := g.Write(data)
	if e == nil {
		e = g.Close()
	} else {
		g.Close()
	}
	if e != nil {
		m.recordError(e)
		return false
	}
	hb, _ := json.Marshal(header{1, key, stamp, int64(len(data)), digest(data)})
	size := int64(12 + len(hb) + compressed.Len())
	if size > m.cfg.DiskBytes {
		m.mu.Lock()
		m.stats.SkippedLarge++
		m.mu.Unlock()
		return false
	}
	if ok, e := m.owned(true); e != nil || !ok {
		if e != nil {
			m.recordError(e)
		}
		return false
	}
	unlock, e := m.lock()
	if e != nil {
		if !errors.Is(e, ErrBusy) {
			m.recordError(e)
		}
		return false
	}
	defer unlock()
	if _, e = m.clean(false, size, key); e != nil {
		m.recordError(e)
		return false
	}
	// Replacing an invalidated entry must not temporarily double its disk usage.
	destination := filepath.Join(m.cfg.Dir, key+".sac")
	if info, e := os.Lstat(destination); e == nil {
		if !info.Mode().IsRegular() {
			return false
		}
		if e = os.Remove(destination); e != nil {
			m.recordError(e)
			return false
		}
	} else if !os.IsNotExist(e) {
		m.recordError(e)
		return false
	}
	f, e := os.CreateTemp(m.cfg.Dir, "sa-tmp-")
	if e != nil {
		m.recordError(e)
		return false
	}
	temp := f.Name()
	defer os.Remove(temp)
	var prefix [12]byte
	copy(prefix[:8], magic)
	binary.LittleEndian.PutUint32(prefix[8:], uint32(len(hb)))
	for _, b := range [][]byte{prefix[:], hb, compressed.Bytes()} {
		if _, e = f.Write(b); e != nil {
			break
		}
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(temp, filepath.Join(m.cfg.Dir, key+".sac"))
	}
	if e != nil {
		m.recordError(e)
		return false
	}
	m.memPut(key, stamp, data)
	return true
}

func (m *Manager) lock() (func(), error) {
	f, e := os.OpenFile(filepath.Join(m.cfg.Dir, ".maintenance.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = tryLock(f); e != nil {
		f.Close()
		return nil, ErrBusy
	}
	return func() { unlockFile(f); f.Close() }, nil
}

type fileInfo struct {
	name     string
	size     int64
	modified time.Time
}

// Every deletion is a single regular owned cache file, never a recursive directory operation.
func (m *Manager) clean(clear bool, reserve int64, replacing string) (Status, error) {
	status := m.statusBase()
	status.Initialized = true
	dir, e := os.Open(m.cfg.Dir)
	if e != nil {
		return status, e
	}
	defer dir.Close()
	files := []fileInfo{}
	now := time.Now()
	remove := func(name string, size int64) error {
		if e := os.Remove(filepath.Join(m.cfg.Dir, name)); e != nil && !os.IsNotExist(e) {
			return e
		}
		m.mu.Lock()
		m.stats.Evicted++
		m.stats.Reclaimed += size
		m.mu.Unlock()
		return nil
	}
	for {
		entries, e := dir.ReadDir(256)
		if e != nil && e != io.EOF {
			return status, e
		}
		for _, entry := range entries {
			name := entry.Name()
			temp := strings.HasPrefix(name, "sa-tmp-")
			if !validName(name) && !temp {
				continue
			}
			info, e := entry.Info()
			if e != nil {
				continue
			}
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if temp || clear || now.Sub(info.ModTime()) > m.cfg.TTL || info.ModTime().After(now.Add(5*time.Minute)) || info.Size() > m.cfg.EntryBytes+(64<<10) {
				if e = remove(name, info.Size()); e != nil {
					return status, e
				}
				continue
			}
			files = append(files, fileInfo{name, info.Size(), info.ModTime()})
			// Keep scan memory bounded even if a previous cache contains millions of files.
			if len(files) > m.cfg.MaxEntries+256 {
				sort.Slice(files, func(i, j int) bool { return files[i].modified.After(files[j].modified) })
				for _, old := range files[m.cfg.MaxEntries:] {
					if old.name != replacing+".sac" {
						if e = remove(old.name, old.size); e != nil {
							return status, e
						}
					}
				}
				files = files[:m.cfg.MaxEntries]
			}
		}
		if e == io.EOF {
			break
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modified.Before(files[j].modified) })
	var total int64
	count := 0
	for _, f := range files {
		if reserve > 0 && f.name == replacing+".sac" {
			continue
		}
		total += f.size
		count++
	}
	newCount := count
	if reserve > 0 {
		newCount++
	}
	targetBytes, targetCount := m.cfg.DiskBytes, m.cfg.MaxEntries
	if total+reserve > targetBytes || newCount > targetCount {
		targetBytes = targetBytes * 3 / 4
		targetCount = max(1, targetCount*3/4)
	}
	for _, f := range files {
		if total+reserve <= max(targetBytes, reserve) && newCount <= targetCount {
			break
		}
		if reserve > 0 && f.name == replacing+".sac" {
			continue
		}
		if e = remove(f.name, f.size); e != nil {
			return status, e
		}
		total -= f.size
		newCount--
		count--
	}
	status.DiskBytes = total
	status.Entries = count
	status.Stats = m.Stats()
	return status, nil
}
func (m *Manager) statusBase() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{Dir: m.cfg.Dir, MemoryBytes: m.memory, Stats: m.stats, Limits: ConfigView{m.cfg.DiskBytes, m.cfg.MemoryBytes, m.cfg.EntryBytes, m.cfg.MaxEntries, m.cfg.TTL.Hours()}}
}
func (m *Manager) Status() (Status, error) {
	s := m.statusBase()
	ok, e := m.owned(false)
	if e != nil || !ok {
		return s, e
	}
	s.Initialized = true
	d, e := os.Open(m.cfg.Dir)
	if e != nil {
		return s, e
	}
	defer d.Close()
	for {
		entries, e := d.ReadDir(256)
		if e != nil && e != io.EOF {
			return s, e
		}
		for _, entry := range entries {
			info, ie := entry.Info()
			if ie != nil || !info.Mode().IsRegular() {
				continue
			}
			if validName(entry.Name()) {
				s.Entries++
				s.DiskBytes += info.Size()
			} else if strings.HasPrefix(entry.Name(), "sa-tmp-") {
				s.TemporaryBytes += info.Size()
			}
		}
		if e == io.EOF {
			break
		}
	}
	m.mu.Lock()
	s.MemoryBytes = m.memory
	s.Stats = m.stats
	m.mu.Unlock()
	return s, nil
}
func (m *Manager) Prune() (Status, error) {
	m.mu.Lock()
	for el := m.lru.Back(); el != nil; {
		previous := el.Prev()
		v := el.Value.(*memoryEntry)
		if time.Since(v.access) > m.cfg.TTL {
			m.memory -= int64(len(v.data))
			delete(m.entries, v.key)
			m.lru.Remove(el)
		}
		el = previous
	}
	m.mu.Unlock()
	ok, e := m.owned(false)
	if e != nil || !ok {
		return m.statusBase(), e
	}
	unlock, e := m.lock()
	if e != nil {
		return m.statusBase(), e
	}
	defer unlock()
	_, e = m.clean(false, 0, "")
	if e != nil {
		return m.statusBase(), e
	}
	return m.Status()
}
func (m *Manager) Clear() (Status, error) {
	ok, e := m.owned(false)
	if e != nil || !ok {
		if e == nil {
			m.mu.Lock()
			m.lru.Init()
			m.entries = map[string]*list.Element{}
			m.memory = 0
			m.mu.Unlock()
		}
		return m.statusBase(), e
	}
	unlock, e := m.lock()
	if e != nil {
		return m.statusBase(), e
	}
	defer unlock()
	s, e := m.clean(true, 0, "")
	if e == nil {
		m.mu.Lock()
		m.lru.Init()
		m.entries = map[string]*list.Element{}
		m.memory = 0
		m.mu.Unlock()
		s.MemoryBytes = 0
	}
	return s, e
}
