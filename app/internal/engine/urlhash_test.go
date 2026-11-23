package engine

import "testing"

func TestH8(t *testing.T) {
	if h8("") != "" {
		t.Fatal("empty input must stay empty")
	}
	a, b := h8("https://x/a"), h8("https://x/b")
	if len(a) != 8 || a == b || a != h8("https://x/a") {
		t.Fatalf("h8 not a stable 8-char hash: %q %q", a, b)
	}
}

func TestSidHash(t *testing.T) {
	q := sidHash("https://x/v?sid=abc&cd=1")
	f := sidHash("https://x/v#sid=abc&tc=2")
	if q == "" || q != h8("abc") || f != q {
		t.Fatalf("sid hash from query %q, fragment %q, want %q", q, f, h8("abc"))
	}
	if sidHash("https://x/v?cd=1") != "" || sidHash("%zz") != "" {
		t.Fatal("missing sid or bad URL must give an empty hash")
	}
}
