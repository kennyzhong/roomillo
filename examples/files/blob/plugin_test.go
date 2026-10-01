package blob_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"roomillo/examples/files/blob"
)

func TestMemoryRoundTrip(t *testing.T) {
	p := blob.New(blob.NewMemoryStore())
	hash, err := p.Put([]byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if len(hash) != 64 {
		t.Fatalf("bad hash length: %d", len(hash))
	}
	got, err := p.Get(hash)
	if err != nil || string(got) != "hello" {
		t.Fatalf("bad get: %q %v", got, err)
	}
	// 同内容同地址
	hash2, _ := p.Put([]byte("hello"))
	if hash2 != hash {
		t.Fatal("content addressing broken")
	}
	if _, err := p.Get(hash + "0"); err == nil {
		t.Fatal("invalid hash accepted")
	}
}

func TestFSStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := blob.NewFSStore(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	hash, err := s.Put([]byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	// 内容寻址路径：<root>/<hash[:2]>/<hash>
	if _, err := os.Stat(filepath.Join(dir, "blobs", hash[:2], hash)); err != nil {
		t.Fatalf("blob file not at content path: %v", err)
	}
	got, err := s.Get(hash)
	if err != nil || !bytes.Equal(got, []byte("payload")) {
		t.Fatalf("bad get: %q %v", got, err)
	}
	if _, err := s.Get(hash[:63]); err == nil {
		t.Fatal("invalid hash accepted")
	}
}
