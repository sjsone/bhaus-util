package importer

import (
	"context"
	"iter"
	"testing"
)

type fakeImporter struct{ language string }

func (f fakeImporter) Language() string                  { return f.language }
func (fakeImporter) Extensions() []string                { return []string{".fake"} }
func (fakeImporter) Import([]SourceFile) (Result, error) { return Result{}, nil }

func TestRegisterAndGet(t *testing.T) {
	reg := newRegistry()
	reg.register(fakeImporter{language: "fake"})

	got, err := reg.get("fake")
	if err != nil {
		t.Fatalf("get(fake): unexpected error: %v", err)
	}
	if got.Language() != "fake" {
		t.Fatalf("get(fake): got %q, want fake", got.Language())
	}
}

func TestGetUnknownErrors(t *testing.T) {
	reg := newRegistry()
	reg.register(fakeImporter{language: "fake"})
	if _, err := reg.get("missing"); err == nil {
		t.Fatal("get(missing): expected error")
	}
}

func TestAvailableSorted(t *testing.T) {
	reg := newRegistry()
	reg.register(fakeImporter{language: "swift"})
	reg.register(fakeImporter{language: "go"})
	got := reg.available()
	if len(got) != 2 || got[0] != "go" || got[1] != "swift" {
		t.Fatalf("available(): got %v, want [go swift]", got)
	}
}

func (fakeImporter) Stream(context.Context, []SourceFile, Options) iter.Seq2[Event, error] {
	return func(func(Event, error) bool) {}
}
