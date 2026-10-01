package feed_test

import (
	"testing"

	"roomillo/examples/feed/feed"
)

func TestPostAndList(t *testing.T) {
	p := feed.New(feed.NewMemoryStore())

	if _, err := p.Post("c1", "第一帖", 100); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Post("c2", "第二帖", 200); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Post("c3", "", 300); err == nil {
		t.Fatal("empty text accepted")
	}

	posts := p.List(10)
	if len(posts) != 2 {
		t.Fatalf("want 2 posts, got %d", len(posts))
	}
	if posts[0].Text != "第二帖" || posts[1].Text != "第一帖" {
		t.Fatalf("list not newest-first: %+v", posts)
	}

	// ID 单调
	p2 := feed.New(feed.NewMemoryStore())
	a, _ := p2.Post("c1", "a", 1)
	b, _ := p2.Post("c1", "b", 2)
	if b.ID != a.ID+1 {
		t.Fatalf("IDs not monotonic: %d -> %d", a.ID, b.ID)
	}
}
