package gsmap_test

import (
	"bytes"
	"testing"

	"roomillo/examples/mapcollab/gsmap"
)

func TestTileKeyValidation(t *testing.T) {
	if _, err := gsmap.TileKey(3, 5, 6); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if _, err := gsmap.TileKey(3, 8, 0); err == nil { // x 超出 1<<z
		t.Fatal("out-of-range x accepted")
	}
	if _, err := gsmap.TileKey(25, 0, 0); err == nil {
		t.Fatal("zoom 25 accepted")
	}
}

func TestSetAndRegion(t *testing.T) {
	p := gsmap.New(gsmap.NewMemoryStore())
	if _, err := p.SetTile("m1", 2, 1, 0, []byte("tile-1-0")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetTile("m1", 2, 2, 1, []byte("tile-2-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetTile("m1", 2, 1, 3, []byte("tile-1-3")); err != nil {
		t.Fatal(err)
	}

	coords, datas, err := p.Region("m1", 2, 0, 0, 2, 1) // 含 (1,0)(2,1)，不含 (1,3)
	if err != nil {
		t.Fatal(err)
	}
	if len(coords) != 2 || coords[0] != [2]int{1, 0} || coords[1] != [2]int{2, 1} {
		t.Fatalf("bad region coords: %v", coords)
	}
	if string(datas[0]) != "tile-1-0" || string(datas[1]) != "tile-2-1" {
		t.Fatalf("bad region data: %v", datas)
	}

	// 序列化往返
	b, err := p.Serialize("m1")
	if err != nil || !bytes.Contains(b, []byte(`"2/1/0"`)) {
		t.Fatalf("bad serialize: %s", b)
	}
}
