package market

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckpointRoundTrip(t *testing.T) {
	evs := snapshot(key, 1, at(0), 100, 101)
	evs = append(evs, delta(key, 2, at(1), Bid, 100, 12))
	ds := &Dataset{Version: "v1", Label: "synthetic", Events: evs}
	parts, err := Replay(evs, 1)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := WriteCheckpoint(dir, ds, 1, parts); err != nil {
		t.Fatal(err)
	}
	// Only the finished manifest remains: the temp file was renamed.
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != manifestName {
		t.Fatalf("checkpoint dir: %v %v", entries, err)
	}
	m, err := LoadCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Offset != 3 || m.Version != "v1" {
		t.Fatalf("manifest: %+v", m)
	}

	fresh, err := Replay(evs, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyCheckpoint(m, ds, fresh); err != nil {
		t.Fatalf("retry should match checkpoint: %v", err)
	}

	// A changed replay must fail verification.
	fresh[0].Checksum++
	if err := VerifyCheckpoint(m, ds, fresh); err == nil {
		t.Fatal("checksum mismatch must fail verification")
	}
}

func TestCheckpointVersionMismatch(t *testing.T) {
	ds := &Dataset{Version: "v1", Label: "synthetic", Events: snapshot(key, 1, at(0), 100, 101)}
	parts, err := Replay(ds.Events, 1)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := WriteCheckpoint(dir, ds, 1, parts); err != nil {
		t.Fatal(err)
	}
	m, err := LoadCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	ds.Version = "v2"
	if err := VerifyCheckpoint(m, ds, parts); err == nil {
		t.Fatal("version mismatch must fail verification")
	}
}

func TestCheckpointMissing(t *testing.T) {
	if _, err := LoadCheckpoint(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("want error")
	}
}
