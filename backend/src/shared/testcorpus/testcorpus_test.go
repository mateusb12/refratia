package testcorpus

import "testing"

type recorder struct {
	testing.TB
	failed, skipped bool
}

func (r *recorder) Helper()               {}
func (r *recorder) Skip(...any)           { r.skipped = true; panic(r) }
func (r *recorder) Fatalf(string, ...any) { r.failed = true; panic(r) }
func (r *recorder) Fatal(...any)          { r.failed = true; panic(r) }

func run(f func(*recorder)) (r *recorder) {
	r = &recorder{}
	defer func() { _ = recover() }()
	f(r)
	return r
}

func TestMissingFixtureFailsWhenCorpusPresent(t *testing.T) {
	Dir(t)
	if r := run(func(r *recorder) { Path(r, "no-such-folder/no-such-file.pdf") }); !r.failed {
		t.Fatal("a missing fixture must fail, not skip")
	}
	if r := run(func(r *recorder) { Glob(r, "no-such-folder/*.pdf") }); !r.failed {
		t.Fatal("an empty glob must fail, not skip")
	}
}
