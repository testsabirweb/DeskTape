package market

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Manifest is a published replay checkpoint. It records the input version
// and source offset so a retry can tell whether it is looking at the same
// input, and it stores the checksum of every complete partition.
type Manifest struct {
	Version    string      `json:"version"`
	Label      string      `json:"label"`
	Source     string      `json:"source,omitempty"`
	Seed       *int64      `json:"seed,omitempty"`
	Offset     int         `json:"source_offset"`
	Workers    int         `json:"workers"`
	Partitions []Partition `json:"partitions"`
}

const manifestName = "checkpoint.json"

// WriteCheckpoint publishes a replay manifest atomically: the file is
// written to a temporary name, synced, then renamed over the final path, so
// readers only ever see a complete manifest. It returns the final path.
func WriteCheckpoint(dir string, ds *Dataset, workers int, parts []Partition) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	m := Manifest{
		Version:    ds.Version,
		Label:      ds.Label,
		Source:     ds.Source,
		Seed:       ds.Seed,
		Offset:     sourceOffset(ds),
		Workers:    workers,
		Partitions: parts,
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, manifestName+".*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	final := filepath.Join(dir, manifestName)
	if err := os.Rename(tmpName, final); err != nil {
		return "", err
	}
	return final, nil
}

func sourceOffset(ds *Dataset) int {
	if ds.EventCount > 0 {
		return ds.EventCount
	}
	return len(ds.Events)
}

// LoadCheckpoint reads a manifest from dir.
func LoadCheckpoint(dir string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return nil, err
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("parse checkpoint: %w", err)
	}
	return &m, nil
}

// VerifyCheckpoint checks that a fresh replay still matches a published
// checkpoint: same input version and offset, same partition set, and
// identical checksums and sequence boundaries. It returns an error naming
// the first mismatch.
func VerifyCheckpoint(m *Manifest, ds *Dataset, parts []Partition) error {
	if m.Version != ds.Version {
		return fmt.Errorf("input version %q does not match checkpoint %q", ds.Version, m.Version)
	}
	if m.Source != ds.Source {
		return fmt.Errorf("input source %q does not match checkpoint source %q", ds.Source, m.Source)
	}
	if m.Offset != sourceOffset(ds) {
		return fmt.Errorf("input offset %d does not match checkpoint offset %d", sourceOffset(ds), m.Offset)
	}
	if len(m.Partitions) != len(parts) {
		return fmt.Errorf("checkpoint has %d partitions, replay has %d", len(m.Partitions), len(parts))
	}
	for i := range parts {
		want, got := m.Partitions[i], parts[i]
		if want.Key != got.Key {
			return fmt.Errorf("partition %d: checkpoint key %s, replay key %s", i, want.Key, got.Key)
		}
		if want.Checksum != got.Checksum {
			return fmt.Errorf("partition %s: checksum %016x does not match checkpoint %016x", got.Key, got.Checksum, want.Checksum)
		}
		if want.LastSeq != got.LastSeq {
			return fmt.Errorf("partition %s: last seq %d does not match checkpoint %d", got.Key, got.LastSeq, want.LastSeq)
		}
	}
	return nil
}
