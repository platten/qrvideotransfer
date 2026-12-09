package qrvt

import "time"

// Modulation selects how cells carry bits. Values are the modulation ids of docs/FORMAT.md section 7.
type Modulation uint8

// Modulations. The zero value is not a modulation.
const (
	Gray2 Modulation = 1 // black and white, 1 bit per cell
	Gray4 Modulation = 2 // four greys, 2 bits per cell
	RGB8  Modulation = 3 // eight colours, 3 bits per cell
	Gray8 Modulation = 4 // eight greys in a 10-bit video, 3 bits per cell; not in version 1: refused with ErrNotImplemented
)

// Protection selects the inner code. Values are the inner-code ids of docs/FORMAT.md section 8.
type Protection uint8

// Protection levels. The zero value is not a protection level.
const (
	Fast   Protection = 1 // LDPC rate 5/6, 192-byte shards
	Normal Protection = 2 // LDPC rate 3/4, 128-byte shards
	Robust Protection = 4 // LDPC rate 1/2, 64-byte shards
)

// Compression selects how the archive is compressed before it is protected.
type Compression uint8

// Compression choices.
const (
	CompressAuto Compression = iota // zstd unless a sample shows the data does not compress
	CompressZstd
	CompressXZ
	CompressNone
)

// Profile is the set of encoder settings that shape the video.
type Profile struct {
	Width, Height int        // video pixels
	Cell          int        // 4, 8, 12 or 16
	FPS           int        // display frame rate
	Modulation    Modulation // Gray4, Gray2, RGB8, Gray8
	Protection    Protection // Fast, Normal, Robust
	ParityPercent int        // 5..100
}

// EncodeOptions are the inputs of [Encode].
type EncodeOptions struct {
	Inputs      []string
	Output      string
	Profile     Profile
	Compression Compression            // CompressAuto, CompressZstd, CompressXZ, CompressNone
	Passphrase  func() (string, error) // nil: no encryption
	// SignKey is the private key line of a qrvt key file, "qrvt-private-key-v1:" and the base64 of
	// the 32-byte seed (SECURITY.md section 6), without surrounding white space or line ending.
	// nil: unsigned.
	SignKey  []byte
	DryRun   bool
	Backend  string      // "embedded", "system" or a path
	Workers  int         // 0: the CPU count, reduced to fit memory
	TempDir  string      // "": the system temporary directory
	Progress func(Event) // called from one goroutine; nil allowed
}

// DecodeOptions are the inputs of [Decode].
type DecodeOptions struct {
	Recordings []string
	OutputDir  string
	// StateDir is a folder to keep a decode's progress in, to resume it. Not in version 1: refused
	// with ErrNotImplemented unless "".
	StateDir   string
	Passphrase func() (string, error)
	// VerifyKeys are trusted public key lines, each "qrvt-public-key-v1:" and the base64 of the
	// 32-byte key (SECURITY.md section 6), without surrounding white space or line ending.
	// Non-empty: the transfer must be signed by one of these.
	VerifyKeys [][]byte
	MaxSize    int64 // largest total size that may be unpacked
	// MaxEntries is the largest number of manifest entries that may be unpacked (flag
	// --max-entries). 0 means DefaultMaxEntries, with a manifest of at most
	// DefaultMaxManifestBytes. Otherwise it is 1 to 1,000,000, the format limit, and the manifest
	// may hold at most MaxEntries x 64 MiB / 1,000,000 bytes, rounded down, capped at 64 MiB. A
	// manifest over either limit is a LimitError whose Flag is "--max-entries", or empty when the
	// limits are already the format limits (1,000,000 entries and 64 MiB), which nothing raises.
	MaxEntries int
	Overwrite  bool
	// Report is an optional path for a JSON report. Since M7 it may not be inside OutputDir, where
	// it could replace a decoded file, nor an existing folder, nor an existing file unless
	// Overwrite is set; Decode refuses such a path with ErrReportPath. The path is resolved as the
	// kernel resolves it, its folder's symbolic links followed before "..", and the report is written
	// at that resolved path; a base name of "." or "..", or a trailing separator, is refused too, as
	// is a path whose folder does not exist (since M7's re-review, N1: refused before any decoding,
	// where the write used to fail after it).
	Report  string
	Backend string
	// UnsandboxedHEVC opts in to decoding HEVC recordings in-process with the pure-Go decoder, outside
	// the WebAssembly sandbox (flag --unsandboxed-hevc). Only for recordings the user made: its memory is
	// not bounded against a crafted stream (SECURITY.md).
	UnsandboxedHEVC bool
	Workers         int
	Progress        func(Event)
}

// Default manifest limits of [Decode], a tenth of the format limits of 1,000,000 entries and
// 64 MiB (SECURITY.md section 5). DecodeOptions.MaxEntries raises them.
const (
	// DefaultMaxEntries is the number of manifest entries a decode accepts when
	// DecodeOptions.MaxEntries is 0.
	DefaultMaxEntries = 100000
	// DefaultMaxManifestBytes is the manifest size, in bytes, a decode accepts when
	// DecodeOptions.MaxEntries is 0: 64 MiB / 10, rounded down.
	DefaultMaxManifestBytes = 6710886
)

// CalibrationOptions are the inputs of [CalibrationVideo].
type CalibrationOptions struct {
	Output        string
	Width, Height int // monitor resolution the video is made for
	Backend       string
	Workers       int
	Progress      func(Event)
	TempDir       string // "": the system temporary directory
}

// CalibrationPlan describes the video [CalibrationVideo] makes for a monitor, as
// [PlanCalibration] reports it before any work starts.
type CalibrationPlan struct {
	Width, Height int
	Steps         int           // segments: one display rate, cell size and mode each
	Frames        int           // video frames, at 60 fps
	Duration      time.Duration // the video's length
	Estimate      time.Duration // the expected time to make it with the embedded engine
}

// AnalyzeOptions are the inputs of [AnalyzeCalibration].
type AnalyzeOptions struct {
	Recordings []string
	Backend    string
	// UnsandboxedHEVC opts in to decoding HEVC recordings in-process with the pure-Go decoder, outside
	// the WebAssembly sandbox (flag --unsandboxed-hevc). Only for recordings the user made: its memory is
	// not bounded against a crafted stream (SECURITY.md).
	UnsandboxedHEVC bool
	Workers         int
	Progress        func(Event)
}

// InspectOptions are the inputs of [Inspect].
type InspectOptions struct {
	Path    string // a code video or a recording of one
	Backend string
	// UnsandboxedHEVC opts in to decoding HEVC recordings in-process with the pure-Go decoder, outside
	// the WebAssembly sandbox (flag --unsandboxed-hevc). Only for recordings the user made: its memory is
	// not bounded against a crafted stream (SECURITY.md).
	UnsandboxedHEVC bool
	Workers         int
	Progress        func(Event)
}

// Stage names a step of encoding or decoding.
type Stage uint8

// Stages, in pipeline order.
const (
	StagePack Stage = iota + 1
	StageProtect
	StageRender
	StageEncodeVideo
	StageDecodeVideo
	StageDemodulate
	StageRepair
	StageVerify
	StageUnpack
)

// EventKind says what an [Event] reports.
type EventKind uint8

// Event kinds.
const (
	KindStarted EventKind = iota + 1
	KindProgress
	KindFinished
	KindStats
	KindWarning
)

// Unit is the unit of an event's Done and Total.
type Unit uint8

// Units.
const (
	UnitBytes Unit = iota + 1
	UnitFrames
	UnitBlocks
)

// Event is one progress report. Events are delivered in order from a single goroutine.
type Event struct {
	Time        time.Time
	Stage       Stage
	Kind        EventKind
	Done, Total int64
	Unit        Unit
	Stats       *Stats   // set when Kind is KindStats
	Warn        *Warning // set when Kind is KindWarning
}

// Stats is a snapshot of decoding progress, shown by the dashboard and the report.
type Stats struct {
	Captures      int64   // captures read from the recordings
	FramesSeen    int     // distinct code frames identified
	FramesTotal   int     // F, from the header
	CleanFraction float64 // share of cells assigned to a single code frame
	RawBitErrors  float64 // raw bit error rate before the inner code
	CodewordsOK   int64   // inner codewords that passed their CRC and added a new shard (RawBitErrors is over every decoded codeword)
	BlocksReady   int     // outer-code blocks that can be reconstructed
	BlocksTotal   int
}

// WarningCode identifies a kind of warning.
type WarningCode string

// Warning codes.
const (
	WarnExposureTooLong WarningCode = "ExposureTooLong"
	WarnClipping        WarningCode = "Clipping"
	WarnFramesDropped   WarningCode = "FramesDropped"
	WarnSkippedFile     WarningCode = "SkippedFile"
	WarnDownscaled      WarningCode = "Downscaled"
	// WarnRecompressed: a calibration recording is smaller than 1920x1080, or its bitrate is below
	// 4 Mbit/s, so it may be a re-compressed copy rather than the camera's own file.
	WarnRecompressed WarningCode = "Recompressed"
	// WarnMoire: calibrate read found stripes (moire) across the code, those stripe cancellation
	// removed averaging over 4% of the black-to-white range; the text advises changing the
	// distance. Accepted on the simulator only; not verified on real footage (DESIGN.md section 19).
	WarnMoire WarningCode = "Moire"
	// WarnEngineInProcess: no engine worker process could be started (the host did not call
	// EngineWorker first in main, or starting one failed), so the video engine runs in this process
	// with close-on-cancel on, with the same guarantees but 4 to 11 times slower.
	WarnEngineInProcess WarningCode = "EngineInProcess"
	// WarnReceiverLimit: the transfer's manifest exceeds a decoder's default limits
	// (DefaultMaxEntries, DefaultMaxManifestBytes), so the receiver must decode with the
	// --max-entries value the warning names.
	WarnReceiverLimit WarningCode = "ReceiverLimit"
	// WarnWorkersReduced: DecodeOptions.Workers asked for more vision workers than the decode's
	// memory budget allows for the recording's capture size; fewer are used.
	WarnWorkersReduced WarningCode = "WorkersReduced"
)

// Warning is a condition the user should know about that does not stop the work.
type Warning struct {
	Code WarningCode
	Text string // one sentence for a person
}

// StreamInfo is what a code video carries, as reported by [Inspect].
type StreamInfo struct {
	Session uint64
	// Width and Height are the pixels of the input video as probed: for a code video the code's,
	// for a filmed recording the camera's, not the code's (its grid is GridX by GridY cells).
	Width, Height int
	GridX, GridY  int
	Modulation    Modulation
	Protection    Protection
	Frames        int // F
	FPS           int // display rate; 0 if unknown
	StreamLen     int64
	ShardSize     int
	Blocks, K, M  int
	StreamHash    [16]byte // first 16 bytes of the SHA-256 of the stream
	// Descriptor is set when the stream descriptor was read. When it is not, [Inspect] returns the
	// frame header's fields only (Width, Height, GridX, GridY, Modulation, Protection, Frames)
	// beside its error, and the rest is zero.
	Descriptor bool
}

// EncodeReport describes a finished (or, with DryRun, planned) encode.
type EncodeReport struct {
	Output       string
	Profile      Profile // the profile actually used, after size reduction
	Session      uint64
	Files        int
	ArchiveLen   int64 // bytes before compression
	StreamLen    int64
	Blocks, K, M int
	Frames       int
	Duration     time.Duration // one loop of the video
	VideoBytes   int64         // estimated with DryRun
	Warnings     []Warning
}

// DecodeReport describes a finished decode; it is also written as JSON with DecodeOptions.Report.
type DecodeReport struct {
	OutputDir     string
	Session       uint64
	Files         int
	Bytes         int64
	Captures      int64
	FramesSeen    int
	FramesTotal   int
	CleanFraction float64
	Encrypted     bool
	Signed        bool
	SignerKey     []byte // the signer's raw 32-byte Ed25519 public key, when signed
	Warnings      []Warning
	// CapturesRecorded are the captures the recordings opened hold, as their probes announced; 0
	// when a probe did not know its frame count. Decode stops reading once it has enough, so it
	// had enough after Captures of them, and a recording after that one is not opened or counted.
	CapturesRecorded int64
}

// Recommendation is the outcome of [AnalyzeCalibration].
type Recommendation struct {
	Profile     Profile
	Command     string  // the suggested encode command line
	BytesPerSec float64 // planning rate
	Warnings    []Warning
	// Measured is set when the setting is not established (DESIGN.md section 11) and only the
	// user's own recording supports it: its step passed with margin. It is shown as "measured on
	// your device" and holds for this user's recommendation only.
	Measured bool
	// Steps are what each step of the calibration video measured, by display rate, cell size and
	// mode in the video's order, then fast, normal and robust.
	Steps []CalibrationStep
	// BestEstablished is the fastest step established in general (DESIGN.md section 11) that
	// passed and is feasible for the camera; nil when none did. It is the recommended setting
	// unless that is Measured, when both are shown.
	BestEstablished *CalibrationStep
	// Recordings are the recordings measured, in the order given: size, frame rate and bitrate.
	Recordings []CalibrationRecording
}

// CalibrationRecording is one recording [AnalyzeCalibration] measured, as its probe and file size
// give it.
type CalibrationRecording struct {
	Width, Height int
	FPS           float64 // frame rate, such as 59.96 for a phone's "60 fps"
	Bitrate       float64 // bits per second, the file's size over its duration; 0 when that is unknown
}

// CalibrationStep is one step of the calibration video, decoded with one protection level, as
// [AnalyzeCalibration] measured it.
type CalibrationStep struct {
	FPS           int // display rate
	Cell          int
	Modulation    Modulation
	Protection    Protection
	GridX, GridY  int
	PixelsPerCell float64 // camera pixels per cell side, measured
	Frames        int     // the step's code frames
	FramesSeen    int
	Codewords     int // codewords of the frames seen
	Decoded       int // of those, decoded to the calibration's all-zero codeword
	Passed        bool
	Margin        bool    // passed with margin
	Established   bool    // established at the camera pixels per cell measured (DESIGN.md section 11)
	BytesPerSec   float64 // planning rate, scaled by the share of the step's codewords decoded
}
