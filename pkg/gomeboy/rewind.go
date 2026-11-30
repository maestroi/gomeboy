package gomeboy

import (
	"errors"
	"fmt"
)

// approxCheckpointBytes is a conservative GB/GBC checkpoint size used only to
// translate MaxBytes into a frame budget. It is not a measured allocation.
const approxCheckpointBytes int64 = 256 << 10

// RewindConfig configures an opt-in bounded in-memory rewind history.
// Zero MaxFrames defaults to 60. MaxBytes, when > 0, further caps the ring
// using approxCheckpointBytes per slot.
type RewindConfig struct {
	MaxFrames int
	MaxBytes  int64
}

// DefaultRewindConfig returns a ~1 second history budget at 60 fps.
func DefaultRewindConfig() RewindConfig {
	return RewindConfig{MaxFrames: 60}
}

type rewindSlot struct {
	frame uint64
	cp    Checkpoint
}

type rewindHistory struct {
	cfg       RewindConfig
	slots     []rewindSlot
	start     int
	count     int
	restoring bool
}

func normalizeRewindConfig(cfg RewindConfig) (RewindConfig, error) {
	if cfg.MaxFrames < 0 {
		return cfg, fmt.Errorf("gomeboy: rewind MaxFrames must be >= 0")
	}
	if cfg.MaxBytes < 0 {
		return cfg, fmt.Errorf("gomeboy: rewind MaxBytes must be >= 0")
	}
	if cfg.MaxFrames == 0 {
		cfg.MaxFrames = 60
	}
	if cfg.MaxBytes > 0 {
		byBytes := int(cfg.MaxBytes / approxCheckpointBytes)
		if byBytes < 1 {
			byBytes = 1
		}
		if cfg.MaxFrames > byBytes {
			cfg.MaxFrames = byBytes
		}
	}
	if cfg.MaxFrames > 3600 {
		return cfg, fmt.Errorf("gomeboy: rewind MaxFrames %d exceeds 3600", cfg.MaxFrames)
	}
	return cfg, nil
}

func newRewindHistory(cfg RewindConfig) *rewindHistory {
	return &rewindHistory{
		cfg:   cfg,
		slots: make([]rewindSlot, cfg.MaxFrames),
	}
}

func (h *rewindHistory) clear() {
	if h == nil {
		return
	}
	h.start = 0
	h.count = 0
	for i := range h.slots {
		h.slots[i] = rewindSlot{}
	}
}

func (h *rewindHistory) depth() int {
	if h == nil {
		return 0
	}
	return h.count
}

func (h *rewindHistory) oldestFrame() (uint64, bool) {
	if h == nil || h.count == 0 {
		return 0, false
	}
	return h.slots[h.start].frame, true
}

func (h *rewindHistory) newestFrame() (uint64, bool) {
	if h == nil || h.count == 0 {
		return 0, false
	}
	idx := (h.start + h.count - 1) % len(h.slots)
	return h.slots[idx].frame, true
}

func (h *rewindHistory) push(frame uint64, emu *Emulator) {
	if h == nil || len(h.slots) == 0 {
		return
	}
	// Replace newest if we already captured this frame (e.g. EnableRewind
	// then immediate capture before any step).
	if h.count > 0 {
		newest := (h.start + h.count - 1) % len(h.slots)
		if h.slots[newest].frame == frame {
			emu.CheckpointInto(&h.slots[newest].cp)
			return
		}
	}
	if h.count == len(h.slots) {
		h.start = (h.start + 1) % len(h.slots)
		h.count--
	}
	idx := (h.start + h.count) % len(h.slots)
	h.slots[idx].frame = frame
	emu.CheckpointInto(&h.slots[idx].cp)
	h.count++
}

func (h *rewindHistory) slotForFrame(frame uint64) (*rewindSlot, bool) {
	if h == nil || h.count == 0 {
		return nil, false
	}
	for i := 0; i < h.count; i++ {
		idx := (h.start + i) % len(h.slots)
		if h.slots[idx].frame == frame {
			return &h.slots[idx], true
		}
	}
	return nil, false
}

// truncateAfter keeps slots with frame <= target and drops the rest so the
// restored frame becomes the tip of history.
func (h *rewindHistory) truncateAfter(target uint64) {
	if h == nil || h.count == 0 {
		return
	}
	keep := 0
	for i := 0; i < h.count; i++ {
		idx := (h.start + i) % len(h.slots)
		if h.slots[idx].frame <= target {
			keep++
		} else {
			break
		}
	}
	// Compact kept slots to the front of the ring for simplicity.
	if keep == h.count {
		return
	}
	compact := make([]rewindSlot, len(h.slots))
	for i := 0; i < keep; i++ {
		idx := (h.start + i) % len(h.slots)
		compact[i] = h.slots[idx]
	}
	h.slots = compact
	h.start = 0
	h.count = keep
}

// DesktopRewindConfig returns a ~5 second history budget at 60 fps for the
// GLFW hold-to-rewind control.
func DesktopRewindConfig() RewindConfig {
	return RewindConfig{MaxFrames: 300}
}

// EnsureRewind enables rewind with DesktopRewindConfig when it is not already
// active. It implements emulator.RewindController for desktop frontends.
func (e *Emulator) EnsureRewind() error {
	if e.RewindEnabled() {
		return nil
	}
	return e.EnableRewind(DesktopRewindConfig())
}

// FrameRGB returns the current framebuffer RGB bytes (zero-copy). Callers
// that retain the slice across another step must copy it.
func (e *Emulator) FrameRGB() []byte {
	return e.Frame().RGB
}

// EnableRewind turns on bounded per-frame checkpoint history for this
// emulator. Rewind is opt-in and currently supported for GB/GBC cores only.
// Calling EnableRewind again replaces the previous history.
//
// Side effects that are not part of Checkpoint state (printer output already
// emitted, live network link peers, host-persisted saves, wall-clock RTC sync)
// are not reversed. Disable rewind or avoid those features when exact
// reversibility is required.
func (e *Emulator) EnableRewind(cfg RewindConfig) error {
	if e == nil || e.core == nil {
		return errors.New("gomeboy: emulator core is not initialized")
	}
	if e.core.CoreID() != "gb" {
		return errors.New("gomeboy: rewind is currently GB/GBC only")
	}
	normalized, err := normalizeRewindConfig(cfg)
	if err != nil {
		return err
	}
	e.rewind = newRewindHistory(normalized)
	e.captureRewindFrame()
	return nil
}

// DisableRewind drops rewind history and restores default step behavior.
func (e *Emulator) DisableRewind() {
	if e == nil {
		return
	}
	e.rewind = nil
}

// RewindEnabled reports whether bounded rewind history is active.
func (e *Emulator) RewindEnabled() bool {
	return e != nil && e.rewind != nil
}

// RewindDepth returns how many frames are currently retained.
func (e *Emulator) RewindDepth() int {
	if e == nil || e.rewind == nil {
		return 0
	}
	return e.rewind.depth()
}

// RewindOldestFrame returns the oldest retained frame count, if any.
func (e *Emulator) RewindOldestFrame() (uint64, bool) {
	if e == nil || e.rewind == nil {
		return 0, false
	}
	return e.rewind.oldestFrame()
}

// ClearRewind discards retained history without disabling rewind. The current
// emulator state is captured as the new sole history entry.
func (e *Emulator) ClearRewind() {
	if e == nil || e.rewind == nil {
		return
	}
	e.rewind.clear()
	e.captureRewindFrame()
}

// RewindFrames restores the emulator to n frames earlier, clamped to the
// oldest retained frame. History after the restore point is discarded.
func (e *Emulator) RewindFrames(n int) error {
	if e == nil || e.rewind == nil {
		return errors.New("gomeboy: rewind is not enabled")
	}
	if n <= 0 {
		return nil
	}
	current := e.FrameCount()
	var target uint64
	if uint64(n) >= current {
		oldest, ok := e.rewind.oldestFrame()
		if !ok {
			return errors.New("gomeboy: rewind history is empty")
		}
		target = oldest
	} else {
		target = current - uint64(n)
	}
	return e.RewindToFrame(target)
}

// RewindToFrame restores a previously captured frame. If frame is older than
// the retained window, the oldest retained frame is used.
func (e *Emulator) RewindToFrame(frame uint64) error {
	if e == nil || e.rewind == nil {
		return errors.New("gomeboy: rewind is not enabled")
	}
	oldest, ok := e.rewind.oldestFrame()
	if !ok {
		return errors.New("gomeboy: rewind history is empty")
	}
	if frame < oldest {
		frame = oldest
	}
	newest, _ := e.rewind.newestFrame()
	if frame > newest {
		return fmt.Errorf("gomeboy: rewind frame %d is past the newest retained frame %d", frame, newest)
	}
	slot, ok := e.rewind.slotForFrame(frame)
	if !ok {
		return fmt.Errorf("gomeboy: rewind frame %d is not in history", frame)
	}

	e.rewind.restoring = true
	err := e.RestoreCheckpoint(&slot.cp)
	e.rewind.restoring = false
	if err != nil {
		e.rewind.clear()
		return err
	}
	e.rewind.truncateAfter(frame)
	return nil
}

func (e *Emulator) captureRewindFrame() {
	if e == nil || e.rewind == nil || e.rewind.restoring {
		return
	}
	e.rewind.push(e.FrameCount(), e)
}

func (e *Emulator) rewindNeedsPerFrameSteps() bool {
	return e != nil && e.rewind != nil
}
