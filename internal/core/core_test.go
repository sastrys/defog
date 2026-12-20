package core

import "testing"

func TestTargetRef(t *testing.T) {
	got := TargetRef("./src/main.go", "Loader.Load", 10, 20)
	want := "src/main.go::Loader.Load@10-20"
	if got != want {
		t.Fatalf("TargetRef = %q, want %q", got, want)
	}
}

func TestMatchesKindFunctionIncludesMethod(t *testing.T) {
	if !MatchesKind(Target{Kind: "method"}, "function") {
		t.Fatal("method should match function kind filter")
	}
}
