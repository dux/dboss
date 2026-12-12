package vibe

import (
	"testing"
	"testing/fstest"
)

func TestAssetStampFollowsContent(t *testing.T) {
	stamp := func(files fstest.MapFS) string {
		t.Helper()
		got, err := assetStamp(files, nil)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	base := stamp(fstest.MapFS{"shell.js": {Data: []byte("a")}, "fez/x.fez": {Data: []byte("b")}})
	if again := stamp(fstest.MapFS{"shell.js": {Data: []byte("a")}, "fez/x.fez": {Data: []byte("b")}}); again != base {
		t.Fatalf("same files stamped %q and %q", base, again)
	}
	if edited := stamp(fstest.MapFS{"shell.js": {Data: []byte("a")}, "fez/x.fez": {Data: []byte("c")}}); edited == base {
		t.Fatal("an edited file kept the stamp")
	}
	if renamed := stamp(fstest.MapFS{"shell.js": {Data: []byte("a")}, "fez/y.fez": {Data: []byte("b")}}); renamed == base {
		t.Fatal("a renamed file kept the stamp")
	}
}
