package storage

import "testing"

func TestClean(t *testing.T) {
	cases := map[string]struct {
		out string
		ok  bool
	}{
		"":              {"", true},
		"/":             {"", true},
		"a/b/":          {"a/b", true},
		"a/./b":         {"a/b", true},
		"a/../b":        {"b", true},
		"..":            {"", false},
		"../etc":        {"", false},
		"a/../../etc":   {"", false},
		"..hidden.epub": {"..hidden.epub", true},
	}
	for in, want := range cases {
		out, ok := Clean(in)
		if out != want.out || ok != want.ok {
			t.Errorf("Clean(%q) = %q, %v", in, out, ok)
		}
	}
}
