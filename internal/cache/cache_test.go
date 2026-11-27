package cache

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	c := Defaults(filepath.Join(t.TempDir(), "cache"))
	c.DiskBytes = 16384
	c.MemoryBytes = 4096
	c.EntryBytes = 4096
	c.MaxEntries = 4
	c.TTL = time.Hour
	return c
}
func randomData(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		t.Fatal(e)
	}
	return b
}
func managerFor(t *testing.T, c Config) *Manager {
	t.Helper()
	m, e := New(c)
	if e != nil {
		t.Fatal(e)
	}
	return m
}

func TestCacheRoundTripInvalidationAndBoundedMemory(t *testing.T) {
	cfg := testConfig(t)
	m := managerFor(t, cfg)
	key := Key("db", "session")
	data := randomData(t, 2048)
	if !m.Put(key, "stamp1", data) {
		t.Fatal(m.Stats())
	}
	if got, ok := m.Get(key, "stamp1"); !ok || !bytes.Equal(got, data) {
		t.Fatal("memory cache changed payload")
	}
	m2 := managerFor(t, cfg)
	if got, ok := m2.Get(key, "stamp1"); !ok || !bytes.Equal(got, data) || m2.Stats().DiskHits != 1 {
		t.Fatal("disk cache round trip failed")
	}
	if _, ok := m2.Get(key, "stamp2"); ok {
		t.Fatal("stale source snapshot served")
	}
	if !m2.Put(key, "stamp2", []byte("updated")) {
		t.Fatal(m2.Stats())
	}
	s, e := m2.Status()
	if e != nil || s.Entries != 1 {
		t.Fatal("updates accumulated extra cache files")
	}
	if m.Put(Key("db", "large"), "s", bytes.Repeat([]byte("x"), 4097)) {
		t.Fatal("compressible oversized decoded payload cached")
	}
	for i := 0; i < 20; i++ {
		m.memPut(Key("memory", fmt.Sprint(i)), "s", bytes.Repeat([]byte{byte(i)}, 1024))
	}
	s, e = m.Status()
	if e != nil || s.MemoryBytes > cfg.MemoryBytes || len(m.entries) > cfg.MaxEntries {
		t.Fatal("memory LRU exceeded limits")
	}
	if m.Put("../escape", "s", []byte("x")) {
		t.Fatal("unsafe cache key accepted")
	}
}

func TestLRUEvictionTTLAndOwnedCleanup(t *testing.T) {
	cfg := testConfig(t)
	m := managerFor(t, cfg)
	data := randomData(t, 1024)
	keys := []string{}
	for i := 0; i < 4; i++ {
		key := Key("db", fmt.Sprint(i))
		keys = append(keys, key)
		if !m.Put(key, "s", data) {
			t.Fatal(m.Stats())
		}
		at := time.Now().Add(-time.Duration(5-i) * time.Minute)
		if e := os.Chtimes(filepath.Join(cfg.Dir, key+".sac"), at, at); e != nil {
			t.Fatal(e)
		}
	}
	if _, ok := m.Get(keys[0], "s"); !ok {
		t.Fatal("touch failed")
	}
	if !m.Put(Key("db", "new"), "s", data) {
		t.Fatal(m.Stats())
	}
	if _, e := os.Stat(filepath.Join(cfg.Dir, keys[0]+".sac")); e != nil {
		t.Fatal("recently accessed entry evicted")
	}
	for _, key := range keys[1:3] {
		if _, e := os.Stat(filepath.Join(cfg.Dir, key+".sac")); !os.IsNotExist(e) {
			t.Fatal("least recently used entry retained beyond hysteresis target")
		}
	}
	old := filepath.Join(cfg.Dir, keys[0]+".sac")
	at := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(old, at, at)
	unknown := filepath.Join(cfg.Dir, "notes.txt")
	if e := os.WriteFile(unknown, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	sub := filepath.Join(cfg.Dir, Key("db", "directory")+".sac")
	if e := os.Mkdir(sub, 0700); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(sub, "keep.txt"), []byte("keep"), 0600)
	orphan := filepath.Join(cfg.Dir, "sa-tmp-orphan")
	_ = os.WriteFile(orphan, []byte("unfinished"), 0600)
	huge := filepath.Join(cfg.Dir, Key("db", "huge")+".sac")
	f, e := os.Create(huge)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(8 << 20); e != nil {
		t.Fatal(e)
	}
	f.Close()
	m2 := managerFor(t, cfg)
	s, e := m2.Prune()
	if e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{old, orphan, huge} {
		if _, e := os.Stat(path); !os.IsNotExist(e) {
			t.Fatalf("stale/huge cache retained: %s", path)
		}
	}
	if s.Stats.Reclaimed < 8<<20 || s.DiskBytes > cfg.DiskBytes {
		t.Fatal("reclaimed bytes or disk cap incorrect")
	}
	if _, e = m2.Clear(); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(unknown); e != nil || string(b) != "keep" {
		t.Fatal("unowned file removed")
	}
	if _, e := os.Stat(filepath.Join(sub, "keep.txt")); e != nil {
		t.Fatal("cleanup recursively traversed a directory")
	}
}

func TestCorruptionDecompressionBoundAndForeignDirectory(t *testing.T) {
	cfg := testConfig(t)
	m := managerFor(t, cfg)
	key := Key("db", "s")
	if !m.Put(key, "v", []byte("valid")) {
		t.Fatal(m.Stats())
	}
	path := filepath.Join(cfg.Dir, key+".sac")
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	b[len(b)-5] ^= 0xff
	if e = os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	m2 := managerFor(t, cfg)
	if _, ok := m2.Get(key, "v"); ok {
		t.Fatal("corrupt compressed data accepted")
	}
	if m2.Stats().Errors == 0 {
		t.Fatal("cache corruption unreported")
	}
	if !m2.Put(key, "v", []byte("rebuilt")) {
		t.Fatal("corrupt entry not replaceable")
	}
	foreign := filepath.Join(t.TempDir(), "foreign")
	_ = os.Mkdir(foreign, 0700)
	sentinel := filepath.Join(foreign, key+".sac")
	_ = os.WriteFile(sentinel, []byte("user data"), 0600)
	cfg.Dir = foreign
	other := managerFor(t, cfg)
	if _, e = other.Clear(); e == nil {
		t.Fatal("foreign directory accepted for clearing")
	}
	if other.Put(key, "v", []byte("new")) {
		t.Fatal("foreign directory taken over")
	}
	if b, e = os.ReadFile(sentinel); e != nil || string(b) != "user data" {
		t.Fatal("foreign file modified")
	}
}

func TestConcurrentWritersAndOSLock(t *testing.T) {
	cfg := testConfig(t)
	a, b := managerFor(t, cfg), managerFor(t, cfg)
	if !a.Put(Key("db", "init"), "s", []byte("init")) {
		t.Fatal(a.Stats())
	}
	unlock, e := a.lock()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.Clear(); !errors.Is(e, ErrBusy) {
		unlock()
		t.Fatalf("concurrent maintenance lock not respected: %v", e)
	}
	unlock()
	data := randomData(t, 2048)
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			m := a
			if n%2 == 0 {
				m = b
			}
			m.Put(Key("db", fmt.Sprint(n)), "s", data)
		}(i)
	}
	wg.Wait()
	s, e := a.Status()
	if e != nil || s.DiskBytes > cfg.DiskBytes || s.Entries > cfg.MaxEntries || s.TemporaryBytes != 0 {
		t.Fatalf("concurrent writes exceeded limits: %+v %v", s, e)
	}
}
