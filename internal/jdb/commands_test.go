package jdb

import "testing"

func TestParseThreads(t *testing.T) {
	out := `Group system:
  (java.lang.ref.Reference$ReferenceHandler)482 Reference Handler   running
  (java.lang.Thread)483                        Finalizer           cond. waiting
  (java.lang.Thread)484                        Signal Dispatcher   running
Group main:
  (java.lang.Thread)1                          main                running
`
	ts := ParseThreads(out)
	if len(ts) != 4 {
		t.Fatalf("expected 4 threads, got %d: %+v", len(ts), ts)
	}

	main := ts[3]
	if main.ID != "1" || main.Name != "main" || main.State != "running" {
		t.Fatalf("main thread wrong: %+v", main)
	}
	if main.Type != "java.lang.Thread" {
		t.Fatalf("main type wrong: %s", main.Type)
	}

	ref := ts[0]
	if ref.ID != "482" || ref.Name != "Reference Handler" || ref.State != "running" {
		t.Fatalf("reference handler wrong: %+v", ref)
	}
}
