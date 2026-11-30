package qrvt

// The real-device harness (DESIGN.md section 17): not written yet.

import (
	"context"
	"errors"
	"time"
)

const rdManifestName = "realdevice.json"

type rdManifest struct {
	Version int       `json:"version"`
	Backend string    `json:"backend,omitempty"`
	Entries []rdEntry `json:"entries"`
}

type rdEntry struct {
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	Recordings     []string   `json:"recordings"`
	SHA256         string     `json:"sha256,omitempty"`
	Recommendation *rdSetting `json:"recommendation,omitempty"`
	Established    *rdSetting `json:"established,omitempty"`
}

type rdSetting struct {
	FPS        int     `json:"fps"`
	Cell       int     `json:"cell"`
	Mode       string  `json:"mode"`
	Protection string  `json:"protection"`
	KiBPerSec  float64 `json:"kib_per_sec"`
	Measured   bool    `json:"measured,omitempty"`
}

func (s rdSetting) String() string { return "" }

func rdLoad(dir string) (*rdManifest, error) { return nil, errors.New("not yet") }

type rdResult struct {
	Name, Kind         string
	Pass               bool
	Detail             string
	Wall               time.Duration
	FramesSeen, Frames int
	Clean              float64
	Used, Captures     int64
	Tail               time.Duration
	Warnings           []WarningCode
}

func rdRun(ctx context.Context, dir, backend string, e rdEntry, out string) rdResult {
	return rdResult{}
}

func rdOutputHash(dir string) (string, error) { return "", nil }

const rdHeader = ""

func (r rdResult) row() string { return "" }
