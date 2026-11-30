package gomeboy

import (
	"crypto/sha256"
	"testing"
)

func observe(e *Emulator) (frame, cycle uint64, mem [32]byte) {
	frame = e.FrameCount()
	cycle = e.Cycle()
	var buf [4096]byte
	e.PeekInto(0xC000, buf[:])
	mem = sha256.Sum256(buf[:])
	return frame, cycle, mem
}

func TestRewindExactFrameObservation(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	if err := e.EnableRewind(RewindConfig{MaxFrames: 32}); err != nil {
		t.Fatal(err)
	}

	type snap struct {
		frame, cycle uint64
		mem          [32]byte
	}
	recorded := make(map[uint64]snap)
	for i := 0; i < 20; i++ {
		e.StepFrame()
		f, c, m := observe(e)
		recorded[f] = snap{f, c, m}
	}

	target := e.FrameCount() - 7
	if err := e.RewindToFrame(target); err != nil {
		t.Fatal(err)
	}
	f, c, m := observe(e)
	want := recorded[target]
	if f != want.frame || c != want.cycle || m != want.mem {
		t.Fatalf("rewind observation mismatch at frame %d", target)
	}
}

func TestRewindFramesAndTruncateFuture(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	if err := e.EnableRewind(DefaultRewindConfig()); err != nil {
		t.Fatal(err)
	}
	e.StepFrames(15)
	before := e.FrameCount()
	if err := e.RewindFrames(5); err != nil {
		t.Fatal(err)
	}
	if e.FrameCount() != before-5 {
		t.Fatalf("FrameCount = %d, want %d", e.FrameCount(), before-5)
	}
	if newest, ok := e.rewind.newestFrame(); !ok || newest != e.FrameCount() {
		t.Fatalf("newest retained frame = %v ok=%v, want %d", newest, ok, e.FrameCount())
	}

	depthAfter := e.RewindDepth()
	e.StepFrames(3)
	if e.RewindDepth() != depthAfter+3 {
		t.Fatalf("depth = %d, want %d", e.RewindDepth(), depthAfter+3)
	}
}

func TestRewindRingBound(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	if err := e.EnableRewind(RewindConfig{MaxFrames: 8}); err != nil {
		t.Fatal(err)
	}
	e.StepFrames(30)
	if e.RewindDepth() != 8 {
		t.Fatalf("depth = %d, want 8", e.RewindDepth())
	}
	oldest, ok := e.RewindOldestFrame()
	if !ok {
		t.Fatal("expected oldest frame")
	}
	if err := e.RewindToFrame(0); err != nil {
		t.Fatal(err)
	}
	if e.FrameCount() != oldest {
		t.Fatalf("clamped FrameCount = %d, want oldest %d", e.FrameCount(), oldest)
	}
}

func TestRewindMaxBytesCapsFrames(t *testing.T) {
	cfg, err := normalizeRewindConfig(RewindConfig{MaxFrames: 100, MaxBytes: approxCheckpointBytes * 3})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxFrames != 3 {
		t.Fatalf("MaxFrames = %d, want 3", cfg.MaxFrames)
	}
}

func TestRewindClearedOnReset(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	if err := e.EnableRewind(RewindConfig{MaxFrames: 16}); err != nil {
		t.Fatal(err)
	}
	e.StepFrames(10)
	if e.RewindDepth() == 0 {
		t.Fatal("expected history before reset")
	}
	e.Reset()
	if e.RewindDepth() != 0 {
		t.Fatalf("depth after reset = %d, want 0 (cleared by discontinuity)", e.RewindDepth())
	}
	e.StepFrame()
	if e.RewindDepth() != 1 {
		t.Fatalf("depth after first post-reset frame = %d, want 1", e.RewindDepth())
	}
}

func TestRewindDisabledByDefaultNoAllocPath(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.RewindEnabled() || e.RewindDepth() != 0 {
		t.Fatal("rewind should be off by default")
	}
	e.StepFrames(5)
	if e.RewindDepth() != 0 {
		t.Fatal("disabled rewind must not capture")
	}
}

func TestRewindGBOnly(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.EnableRewind(DefaultRewindConfig()); err != nil {
		t.Fatal(err)
	}
	e.DisableRewind()
	if e.RewindEnabled() {
		t.Fatal("expected disabled")
	}
}

func TestEnsureRewindDesktopBudget(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.EnsureRewind(); err != nil {
		t.Fatal(err)
	}
	if !e.RewindEnabled() {
		t.Fatal("expected enabled")
	}
	if e.rewind.cfg.MaxFrames != DesktopRewindConfig().MaxFrames {
		t.Fatalf("MaxFrames = %d, want %d", e.rewind.cfg.MaxFrames, DesktopRewindConfig().MaxFrames)
	}
	if err := e.EnsureRewind(); err != nil {
		t.Fatal(err)
	}
}

func TestRewindResumeBuildsNewTip(t *testing.T) {
	e, err := New(WithROMBytes(perfROM()), Headless(), WithoutVideo())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	if err := e.EnableRewind(RewindConfig{MaxFrames: 64}); err != nil {
		t.Fatal(err)
	}
	e.StepFrames(10)
	branch := e.FrameCount() - 4
	if err := e.RewindToFrame(branch); err != nil {
		t.Fatal(err)
	}
	f, c, m := observe(e)

	e.Press(ButtonA)
	e.StepFrames(4)
	e.Release(ButtonA)
	if e.FrameCount() != branch+4 {
		t.Fatalf("FrameCount = %d, want %d", e.FrameCount(), branch+4)
	}

	if err := e.RewindToFrame(branch); err != nil {
		t.Fatal(err)
	}
	f2, c2, m2 := observe(e)
	if f2 != f || c2 != c || m2 != m {
		t.Fatal("second rewind to branch should restore the same observation")
	}
}
